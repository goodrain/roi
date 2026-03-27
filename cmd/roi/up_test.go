package roi

import (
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

func snapshotUpFlags() func() {
	phaseRKE2 := upPhaseRKE2
	phaseMySQL := upPhaseMySQL
	phaseRainbond := upPhaseRainbond
	storageLVM := upStorageLVM
	storageNFS := upStorageNFS
	storageNFSProvisioner := upStorageNFSProvisioner

	return func() {
		upPhaseRKE2 = phaseRKE2
		upPhaseMySQL = phaseMySQL
		upPhaseRainbond = phaseRainbond
		upStorageLVM = storageLVM
		upStorageNFS = storageNFS
		upStorageNFSProvisioner = storageNFSProvisioner
	}
}
