package preflight

import (
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
)

func TestStorageValidatorAddsPathSpaceBlockerWhenInstallPathIsTooSmall(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: map[string]fakeCommandResult{
					availableSpaceCommand("/var/lib/rancher/rke2"): {stdout: "10\n"},
					availableSpaceCommand("/opt/rainbond"):         {stdout: "80\n"},
				},
			},
		},
	}

	report := NewReport()
	validator := NewStorageValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.Blockers) == 0 {
		t.Fatal("expected path space blocker, got none")
	}
	if !strings.Contains(report.Blockers[0].Message, "/var/lib/rancher/rke2") {
		t.Fatalf("expected rke2 path blocker, got %#v", report.Blockers)
	}
}

func TestStorageValidatorUsesFortyGBMinimumForRKE2AndRainbondPaths(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: map[string]fakeCommandResult{
					availableSpaceCommand("/var/lib/rancher/rke2"): {stdout: "30\n"},
					availableSpaceCommand("/opt/rainbond"):         {stdout: "30\n"},
				},
			},
		},
	}

	report := NewReport()
	validator := NewStorageValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.Blockers) < 2 {
		t.Fatalf("expected both rke2 and rainbond path blockers, got %#v", report.Blockers)
	}
}

func TestStorageValidatorAddsLVMDeviceBlockerWhenDeviceIsMissing(t *testing.T) {
	cluster := validPreflightCluster()
	cluster.Storage.LVM.Enabled = true
	cluster.Storage.LVM.NodeDevices = map[string][]string{
		"node1": {"/dev/vdb"},
	}

	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: map[string]fakeCommandResult{
					availableSpaceCommand("/var/lib/rancher/rke2"):        {stdout: "50\n"},
					availableSpaceCommand("/opt/rainbond"):                {stdout: "80\n"},
					"test -e /dev/vdb && echo 'exists' || echo 'missing'": {stdout: "missing\n"},
				},
			},
		},
	}

	report := NewReport()
	validator := NewStorageValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.Blockers) == 0 {
		t.Fatal("expected LVM device blocker, got none")
	}
	if !strings.Contains(report.Blockers[len(report.Blockers)-1].Message, "/dev/vdb") {
		t.Fatalf("expected device blocker, got %#v", report.Blockers)
	}
}

func TestStorageValidatorChecksHarborAndNFSPathsWhenEnabled(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{
				Name:            "master1",
				Address:         "10.0.0.1",
				InternalAddress: "10.0.0.1",
				User:            "root",
				Password:        "secret",
			},
			{
				Name:            "registry1",
				Address:         "10.0.0.2",
				InternalAddress: "10.0.0.2",
				User:            "root",
				Password:        "secret",
			},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:      []string{"master1"},
			Master:    []string{"master1"},
			NFSServer: []string{"master1"},
			Registry:  []string{"registry1"},
		},
		Kubernetes: v1alpha1.KubernetesConfig{Version: "v1.31.6+rke2r1"},
		Storage: v1alpha1.StorageConfig{
			NFS: v1alpha1.NFSConfig{
				Enabled:   true,
				SharePath: "/nfs-data/k8s",
			},
		},
		Registry: v1alpha1.RegistryConfig{
			Harbor: v1alpha1.HarborConfig{
				Enabled: true,
				DataDir: "/mnt/registry",
			},
		},
		Rainbond: v1alpha1.RainbondConfig{Version: "v6.7.1"},
	}

	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"master1": {
				alive: true,
				results: map[string]fakeCommandResult{
					availableSpaceCommand("/var/lib/rancher/rke2"): {stdout: "50\n"},
					availableSpaceCommand("/opt/rainbond"):         {stdout: "80\n"},
					availableSpaceCommand("/nfs-data/k8s"):         {stdout: "20\n"},
				},
			},
			"registry1": {
				alive: true,
				results: map[string]fakeCommandResult{
					availableSpaceCommand("/mnt/registry"): {stdout: "20\n"},
				},
			},
		},
	}

	report := NewReport()
	validator := NewStorageValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.Blockers) < 2 {
		t.Fatalf("expected both harbor and nfs blockers, got %#v", report.Blockers)
	}
}
