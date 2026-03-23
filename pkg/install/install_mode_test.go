package install

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
)

func TestDetectPackageModeReturnsOnlineWhenRequiredPackagesMissing(t *testing.T) {
	logger.InitForTest()

	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()
	cluster.InstallMode.OfflinePkgDir = t.TempDir()

	createOfflinePackageFixtures(t, cluster.InstallMode.OfflinePkgDir, []string{
		"install.sh",
		fmt.Sprintf("rke2.linux-%s.tar.gz", detectLocalArch()),
		fmt.Sprintf("rke2-images.linux-%s.tar.zst", detectLocalArch()),
		fmt.Sprintf("rainbond-images-%s.tar.zst", detectLocalArch()),
		fmt.Sprintf("nfs-subdir-external-provisioner-%s.tgz", packages.DefaultNFSProvisionerVersion),
	})

	if got := DetectPackageMode(cluster); got != PackageModeOnline {
		t.Fatalf("DetectPackageMode() = %s, want %s when rainbond.tgz is missing", got, PackageModeOnline)
	}
}

func TestDetectPackageModeReturnsOfflineWhenAllRequiredPackagesExist(t *testing.T) {
	logger.InitForTest()

	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()
	cluster.InstallMode.OfflinePkgDir = t.TempDir()

	createOfflinePackageFixtures(t, cluster.InstallMode.OfflinePkgDir, []string{
		"install.sh",
		fmt.Sprintf("rke2.linux-%s.tar.gz", detectLocalArch()),
		fmt.Sprintf("rke2-images.linux-%s.tar.zst", detectLocalArch()),
		fmt.Sprintf("rainbond-images-%s.tar.zst", detectLocalArch()),
		"rainbond.tgz",
		fmt.Sprintf("nfs-subdir-external-provisioner-%s.tgz", packages.DefaultNFSProvisionerVersion),
	})

	if got := DetectPackageMode(cluster); got != PackageModeOffline {
		t.Fatalf("DetectPackageMode() = %s, want %s when all required packages exist", got, PackageModeOffline)
	}
}

func TestValidatePackageModeRejectsIncompleteOfflinePackages(t *testing.T) {
	logger.InitForTest()

	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()
	cluster.InstallMode.OfflinePkgDir = t.TempDir()

	createOfflinePackageFixtures(t, cluster.InstallMode.OfflinePkgDir, []string{
		"install.sh",
		fmt.Sprintf("rke2.linux-%s.tar.gz", detectLocalArch()),
		fmt.Sprintf("rke2-images.linux-%s.tar.zst", detectLocalArch()),
		fmt.Sprintf("rainbond-images-%s.tar.zst", detectLocalArch()),
		fmt.Sprintf("nfs-subdir-external-provisioner-%s.tgz", packages.DefaultNFSProvisionerVersion),
	})

	if err := ValidatePackageMode(PackageModeOffline, cluster); err == nil {
		t.Fatal("ValidatePackageMode() = nil, want error when rainbond.tgz is missing")
	}
}

func createOfflinePackageFixtures(t *testing.T, dir string, names []string) {
	t.Helper()

	for _, name := range names {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte("fixture"), 0644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
}
