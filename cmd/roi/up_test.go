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

func TestNewUpCommandRegistersModeFlagWithOnlineDefault(t *testing.T) {
	cmd := NewUpCommand()

	flag := cmd.Flags().Lookup("mode")
	if flag == nil {
		t.Fatal("mode flag not registered")
	}
	if got := flag.DefValue; got != "online" {
		t.Fatalf("mode flag default = %q, want %q", got, "online")
	}
}

func TestResolveUpPackageModeDefaultsToOnline(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upPackageMode = ""

	got, err := resolveUpPackageMode()
	if err != nil {
		t.Fatalf("resolveUpPackageMode() error = %v, want nil", err)
	}
	if got != install.PackageModeOnline {
		t.Fatalf("resolveUpPackageMode() = %s, want %s", got, install.PackageModeOnline)
	}
}

func TestResolveUpPackageModeSupportsOffline(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upPackageMode = "offline"

	got, err := resolveUpPackageMode()
	if err != nil {
		t.Fatalf("resolveUpPackageMode() error = %v, want nil", err)
	}
	if got != install.PackageModeOffline {
		t.Fatalf("resolveUpPackageMode() = %s, want %s", got, install.PackageModeOffline)
	}
}

func TestResolveUpPackageModeRejectsInvalidValue(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upPackageMode = "invalid"

	if _, err := resolveUpPackageMode(); err == nil {
		t.Fatal("resolveUpPackageMode() = nil, want error for invalid mode")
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
		displayInstallationPlan(cluster, install.ModeSingleNode, []string{"prepare", "rke2", "rainbond"}, cluster.GetFirstServer())
	})

	if !strings.Contains(output, "Registry: External (registry.example.com/rainbond)") {
		t.Fatalf("expected external registry plan output, got:\n%s", output)
	}
}

func TestValidateBootstrapExecutionRejectsNonFullRoleFirstServer(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "node-180", Address: "10.0.0.180", InternalAddress: "10.0.0.180"},
			{Name: "node-181", Address: "10.0.0.181", InternalAddress: "10.0.0.181"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Master: []string{"node-180"},
			Etcd:   []string{"node-181"},
		},
	}

	if _, err := validateBootstrapExecution(cluster); err == nil {
		t.Fatal("validateBootstrapExecution() = nil, want error when first server is not full-role")
	}
}

func TestValidateBootstrapExecutionRejectsWhenNotRunningOnBootstrapNode(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "node-180", Address: "10.0.0.180", InternalAddress: "10.0.0.180"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Master: []string{"node-180"},
			Etcd:   []string{"node-180"},
		},
	}

	if _, err := validateBootstrapExecution(cluster); err == nil {
		t.Fatal("validateBootstrapExecution() = nil, want error when roi is not running on bootstrap node")
	}
}

func TestDisplayInstallationPlanShowsBootstrapNode(t *testing.T) {
	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()

	output := captureStdout(t, func() {
		displayInstallationPlan(cluster, install.ModeSingleNode, []string{"prepare", "rke2"}, cluster.GetFirstServer())
	})

	if !strings.Contains(output, "Bootstrap Node:") {
		t.Fatalf("expected bootstrap node in plan output, got:\n%s", output)
	}
}

func snapshotUpFlags() func() {
	phasePrepare := upPhasePrepare
	phaseRKE2 := upPhaseRKE2
	phaseMySQL := upPhaseMySQL
	phaseRainbond := upPhaseRainbond
	storageNFS := upStorageNFS
	storageNFSProvisioner := upStorageNFSProvisioner
	mode := upPackageMode

	return func() {
		upPhasePrepare = phasePrepare
		upPhaseRKE2 = phaseRKE2
		upPhaseMySQL = phaseMySQL
		upPhaseRainbond = phaseRainbond
		upStorageNFS = storageNFS
		upStorageNFSProvisioner = storageNFSProvisioner
		upPackageMode = mode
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
