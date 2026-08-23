package install

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

func TestValidatePackageModeExplainsMultiArchPackageMismatch(t *testing.T) {
	logger.InitForTest()

	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()
	cluster.InstallMode.OfflinePkgDir = t.TempDir()
	createOfflinePackageFixtures(t, cluster.InstallMode.OfflinePkgDir, getRequiredOfflineFiles(cluster, true))

	err := ValidatePackageMode(PackageModeOffline, cluster)
	if err == nil {
		t.Fatal("ValidatePackageMode() error = nil, want single-architecture validation to reject multiarch image archives")
	}

	for _, want := range []string{
		fmt.Sprintf("rke2-images.linux-%s.tar.zst", detectLocalArch()),
		fmt.Sprintf("rainbond-images-%s.tar.zst", detectLocalArch()),
		"multiarch packages detected",
		"--multiarch",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("ValidatePackageMode() error = %q, want substring %q", err, want)
		}
	}
}

func TestValidatePackageModeMultiArchRequiresCompleteArtifactSet(t *testing.T) {
	logger.InitForTest()

	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()
	cluster.InstallMode.OfflinePkgDir = t.TempDir()

	required := getRequiredOfflineFiles(cluster, true)
	createOfflinePackageFixtures(t, cluster.InstallMode.OfflinePkgDir, required)

	if err := ValidatePackageMode(PackageModeOffline, cluster, true); err != nil {
		t.Fatalf("ValidatePackageMode() error = %v, want complete multiarch set to pass", err)
	}

	for _, name := range []string{
		"rke2.linux-amd64.tar.gz",
		"sha256sum-amd64.txt",
		"rke2.linux-arm64.tar.gz",
		"sha256sum-arm64.txt",
		"rke2-images-multiarch.tar.zst",
		"rke2-runtime-bootstrap-amd64.tar.zst",
		"rke2-runtime-bootstrap-arm64.tar.zst",
		"rainbond-images-multiarch.tar.zst",
	} {
		path := filepath.Join(cluster.InstallMode.OfflinePkgDir, name)
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("multiarch required set does not include %s", name)
		}
		if err := os.Remove(path); err != nil {
			t.Fatalf("remove %s: %v", path, err)
		}
		if err := ValidatePackageMode(PackageModeOffline, cluster, true); err == nil {
			t.Fatalf("ValidatePackageMode() = nil with missing multiarch artifact %s", name)
		}
		createOfflinePackageFixtures(t, cluster.InstallMode.OfflinePkgDir, []string{name})
	}
}

func TestRequiredOfflineFilesRequireCalicoImageOnlyForCalicoCNI(t *testing.T) {
	logger.InitForTest()

	tests := []struct {
		name      string
		cni       string
		multiArch bool
		want      string
	}{
		{
			name: "single architecture calico",
			cni:  "calico",
			want: "rke2-images-calico.linux-" + detectLocalArch() + ".tar.zst",
		},
		{
			name:      "multi architecture calico",
			cni:       "calico",
			multiArch: true,
			want:      "rke2-images-calico-multiarch.tar.zst",
		},
		{
			name: "canal does not require calico images",
			cni:  "canal",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
			cluster.ApplyDefaults()
			cluster.Kubernetes.CNI = tt.cni

			required := getRequiredOfflineFiles(cluster, tt.multiArch)
			if tt.want == "" {
				for _, name := range required {
					if strings.Contains(name, "images-calico") {
						t.Fatalf("required files = %v, did not want a Calico image for CNI %q", required, tt.cni)
					}
				}
				return
			}
			if !containsString(required, tt.want) {
				t.Fatalf("required files = %v, want %q", required, tt.want)
			}
		})
	}
}

func TestNewExecutorMultiArchRejectsSingleArchOfflinePackages(t *testing.T) {
	logger.InitForTest()

	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()
	cluster.InstallMode.OfflinePkgDir = t.TempDir()
	createOfflinePackageFixtures(t, cluster.InstallMode.OfflinePkgDir, getRequiredOfflineFiles(cluster, false))

	_, err := NewExecutor(cluster, &InstallOptions{
		Mode:        ModeSingleNode,
		PackageMode: string(PackageModeOffline),
		MultiArch:   true,
	})
	if err == nil {
		t.Fatal("NewExecutor() error = nil, want multiarch validation to reject single-arch packages")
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

func TestNewExecutorExplicitOfflineModeDoesNotLogOnlineAutoDetection(t *testing.T) {
	logger.InitForTest()

	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()
	cluster.InstallMode.OfflinePkgDir = t.TempDir()

	var output bytes.Buffer
	oldOutput := logger.Log.Out
	logger.Log.SetOutput(&output)
	defer logger.Log.SetOutput(oldOutput)

	_, err := NewExecutor(cluster, &InstallOptions{
		Mode:        ModeSingleNode,
		PackageMode: string(PackageModeOffline),
	})
	if err == nil {
		t.Fatal("NewExecutor() error = nil, want incomplete offline packages to fail validation")
	}

	if strings.Contains(output.String(), "Using ONLINE mode") {
		t.Fatalf("NewExecutor() log output = %q, want no contradictory online mode message", output.String())
	}
	if !strings.Contains(output.String(), "Using OFFLINE mode (--mode offline)") {
		t.Fatalf("NewExecutor() log output = %q, want explicit offline mode message", output.String())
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
