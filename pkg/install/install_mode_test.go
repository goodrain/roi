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

func TestNewExecutorHonorsExplicitOnlinePackageMode(t *testing.T) {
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

	executor, err := NewExecutor(cluster, &InstallOptions{
		Mode:        ModeSingleNode,
		PackageMode: string(PackageModeOnline),
	})
	if err != nil {
		t.Fatalf("NewExecutor() error = %v, want nil", err)
	}
	defer executor.Cleanup()

	if executor.packageMode != PackageModeOnline {
		t.Fatalf("executor.packageMode = %s, want %s", executor.packageMode, PackageModeOnline)
	}
}

func TestNewExecutorHonorsExplicitOfflinePackageMode(t *testing.T) {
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

	executor, err := NewExecutor(cluster, &InstallOptions{
		Mode:        ModeSingleNode,
		PackageMode: string(PackageModeOffline),
	})
	if err != nil {
		t.Fatalf("NewExecutor() error = %v, want nil", err)
	}
	defer executor.Cleanup()

	if executor.packageMode != PackageModeOffline {
		t.Fatalf("executor.packageMode = %s, want %s", executor.packageMode, PackageModeOffline)
	}
}

func TestGetRequiredPhasesSingleNodeUsesPrepare(t *testing.T) {
	logger.InitForTest()

	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()

	got := GetRequiredPhases(ModeSingleNode, cluster)
	if len(got) == 0 || got[0] != "prepare" {
		t.Fatalf("GetRequiredPhases() first phase = %q, want prepare (full=%v)", firstOrEmpty(got), got)
	}

	for _, phase := range got {
		if phase == "check" || phase == "optimize" {
			t.Fatalf("GetRequiredPhases() unexpectedly contains legacy phase %q: %v", phase, got)
		}
	}
}

func TestGetRequiredPhasesProductionDoesNotIncludeLegacyCheckOrOptimize(t *testing.T) {
	logger.InitForTest()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "node1", Address: "10.0.0.1", InternalAddress: "10.0.0.1", User: "root", Password: "pass"},
			{Name: "node2", Address: "10.0.0.2", InternalAddress: "10.0.0.2", User: "root", Password: "pass"},
			{Name: "node3", Address: "10.0.0.3", InternalAddress: "10.0.0.3", User: "root", Password: "pass"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Master: []string{"node1"},
			Worker: []string{"node2", "node3"},
			Etcd:   []string{"node1", "node2", "node3"},
		},
	}
	cluster.ApplyDefaults()

	got := GetRequiredPhases(ModeProduction, cluster)
	if len(got) == 0 || got[0] != "prepare" {
		t.Fatalf("GetRequiredPhases() first phase = %q, want prepare (full=%v)", firstOrEmpty(got), got)
	}

	for _, phase := range got {
		if phase == "check" || phase == "optimize" {
			t.Fatalf("GetRequiredPhases() unexpectedly contains legacy phase %q: %v", phase, got)
		}
	}
}

func firstOrEmpty(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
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
