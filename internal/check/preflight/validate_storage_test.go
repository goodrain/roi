package preflight

import (
	"fmt"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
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
					availableSpaceCommand("/var/lib/rancher/rke2"): spaceResultGiB(10),
					availableSpaceCommand("/opt/rainbond"):         spaceResultGiB(80),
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

func TestStorageValidatorAllowsThirtyThreeGiBForRKE2AndRainbondPaths(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: map[string]fakeCommandResult{
					availableSpaceCommand("/var/lib/rancher/rke2"): spaceResultGiB(33),
					availableSpaceCommand("/opt/rainbond"):         spaceResultGiB(33),
				},
			},
		},
	}

	report := NewReport()
	validator := NewStorageValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.Blockers) != 0 {
		t.Fatalf("33 GiB must pass for both install paths, got %#v", report.Blockers)
	}
}

func TestStorageValidatorChecksNFSPathWhenEnabled(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{
				Name:            "master1",
				Address:         "10.0.0.1",
				InternalAddress: "10.0.0.1",
				User:            "root",
				Password:        "secret",
			},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:      []string{"master1"},
			Master:    []string{"master1"},
			NFSServer: []string{"master1"},
		},
		Kubernetes: v1alpha1.KubernetesConfig{Version: "v1.31.6+rke2r1"},
		Storage: v1alpha1.StorageConfig{
			NFS: v1alpha1.NFSConfig{
				Enabled:   true,
				SharePath: "/nfs-data/k8s",
			},
		},
		Rainbond: v1alpha1.RainbondConfig{Version: version.RainbondVersion},
	}

	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"master1": {
				alive: true,
				results: map[string]fakeCommandResult{
					availableSpaceCommand("/var/lib/rancher/rke2"): spaceResultGiB(50),
					availableSpaceCommand("/opt/rainbond"):         spaceResultGiB(80),
					availableSpaceCommand("/nfs-data/k8s"):         spaceResultGiB(20),
				},
			},
		},
	}

	report := NewReport()
	validator := NewStorageValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.Blockers) != 1 {
		t.Fatalf("expected one nfs blocker, got %#v", report.Blockers)
	}
}

func spaceResultGiB(gib int64) fakeCommandResult {
	return fakeCommandResult{stdout: fmt.Sprintf("%d\n", gib*1024*1024*1024)}
}

func TestStorageValidatorRequiresMoreThanTwentyGiBOnEveryInstallPath(t *testing.T) {
	for _, available := range []int64{0, 21474836479, 21474836480, 21474836481, 35433480192} {
		t.Run(fmt.Sprintf("%d bytes", available), func(t *testing.T) {
			cluster := validPreflightCluster()
			cluster.RoleGroups.NFSServer = []string{"node1"}
			cluster.Storage.NFS = v1alpha1.NFSConfig{Enabled: true, SharePath: "/nfs-data/k8s"}
			commands := map[string]fakeCommandResult{}
			for _, path := range []string{"/var/lib/rancher/rke2", "/opt/rainbond", "/nfs-data/k8s"} {
				commands[availableSpaceCommand(path)] = fakeCommandResult{stdout: fmt.Sprintf("%d\n", available)}
			}
			manager := &fakeSSHManager{connections: map[string]*fakeSSHConnection{
				"node1": {alive: true, results: commands},
			}}
			report := NewReport()
			if err := NewStorageValidator(cluster, manager).Validate(report); err != nil {
				t.Fatal(err)
			}
			want := 0
			if available <= 21474836480 {
				want = 3
			}
			if len(report.Blockers) != want {
				t.Fatalf("blockers=%+v, want %d", report.Blockers, want)
			}
		})
	}
}

func TestStorageValidatorRejectsInvalidCapacity(t *testing.T) {
	for _, output := range []string{"", "unknown", "-1", "999999999999999999999999999999"} {
		t.Run(output, func(t *testing.T) {
			manager := &fakeSSHManager{connections: map[string]*fakeSSHConnection{
				"node1": {alive: true, results: map[string]fakeCommandResult{
					availableSpaceCommand("/var/lib/rancher/rke2"): {stdout: output},
					availableSpaceCommand("/opt/rainbond"):         spaceResultGiB(80),
				}},
			}}
			if err := NewStorageValidator(validPreflightCluster(), manager).Validate(NewReport()); err == nil {
				t.Fatal("invalid capacity must stop validation")
			}
		})
	}
}
