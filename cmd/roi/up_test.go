package roi

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/install"
)

func TestDeterminePhasesPrependsPrepareForInstallPhaseFlags(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upPhaseRKE2 = true

	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()

	got := determinePhases(install.ModeSingleNode, cluster)
	want := []string{"prepare", "rke2"}
	if len(got) != len(want) {
		t.Fatalf("determinePhases() length = %d, want %d (%v)", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("determinePhases()[%d] = %q, want %q (full=%v)", i, got[i], want[i], got)
		}
	}
}

func TestDeterminePhasesSupportsPrepareOnlyFlag(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upPhasePrepare = true

	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()

	got := determinePhases(install.ModeSingleNode, cluster)
	want := []string{"prepare"}
	if len(got) != len(want) {
		t.Fatalf("determinePhases() length = %d, want %d (%v)", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("determinePhases()[%d] = %q, want %q (full=%v)", i, got[i], want[i], got)
		}
	}
}

func TestNewUpCommandHidesPrepareFlag(t *testing.T) {
	cmd := NewUpCommand()

	flag := cmd.Flags().Lookup("prepare")
	if flag == nil {
		t.Fatal("prepare flag not registered")
	}
	if !flag.Hidden {
		t.Fatal("prepare flag should be hidden")
	}
}

func TestNewUpCommandDoesNotRegisterStorageLVMFlag(t *testing.T) {
	cmd := NewUpCommand()

	if flag := cmd.Flags().Lookup("storage-lvm"); flag != nil {
		t.Fatalf("storage-lvm flag should be removed, got %#v", flag)
	}
}

func TestDisplayInstallationPlanShowsExternalRegistryWhenConfigured(t *testing.T) {
	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.Registry.External = v1alpha1.ExternalRegistryConfig{
		Enabled:   true,
		Domain:    "registry.example.com",
		Namespace: "rainbond",
		Username:  "admin",
		Password:  "secret",
	}
	cluster.ApplyDefaults()

	output := captureStdout(t, func() {
		displayInstallationPlan(cluster, install.ModeSingleNode, []string{"prepare", "rke2", "rainbond"})
	})

	if !strings.Contains(output, "Registry: External (registry.example.com/rainbond)") {
		t.Fatalf("expected external registry plan output, got:\n%s", output)
	}
}

func snapshotUpFlags() func() {
	phasePrepare := upPhasePrepare
	phaseRKE2 := upPhaseRKE2
	phaseMySQL := upPhaseMySQL
	phaseRainbond := upPhaseRainbond
	storageNFS := upStorageNFS
	storageNFSProvisioner := upStorageNFSProvisioner

	return func() {
		upPhasePrepare = phasePrepare
		upPhaseRKE2 = phaseRKE2
		upPhaseMySQL = phaseMySQL
		upPhaseRainbond = phaseRainbond
		upStorageNFS = storageNFS
		upStorageNFSProvisioner = storageNFSProvisioner
	}
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe() error = %v", err)
	}

	os.Stdout = w
	defer func() {
		os.Stdout = oldStdout
	}()

	outputCh := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		outputCh <- buf.String()
	}()

	fn()

	_ = w.Close()
	return <-outputCh
}
