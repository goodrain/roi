package preflight

import (
	"errors"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
)

func TestHostValidatorAddsDNSBlockerWhenNoNameserverConfigured(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					"test -f /etc/resolv.conf && cat /etc/resolv.conf": {stdout: "# empty\nsearch local\n"},
				}),
			},
		},
	}

	report := NewReport()
	validator := NewHostValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.Blockers) == 0 {
		t.Fatal("expected DNS blocker, got none")
	}
	if !strings.Contains(report.Blockers[0].Message, "No nameserver found") {
		t.Fatalf("expected DNS blocker message, got %#v", report.Blockers)
	}
}

func TestHostValidatorAddsNTPWarningWhenUnsynchronizedButClockSkewAcceptable(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					"timedatectl show --property=NTPSynchronized --value 2>/dev/null": {stdout: "no\n"},
				}),
			},
		},
	}

	report := NewReport()
	validator := NewHostValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.Blockers) != 0 {
		t.Fatalf("expected no NTP blocker when only timedatectl reports unsynchronized, got %#v", report.Blockers)
	}
	if len(report.Warnings) == 0 {
		t.Fatal("expected NTP warning, got none")
	}
	if !strings.Contains(report.Warnings[0].Message, "time synchronization is not confirmed") {
		t.Fatalf("expected NTP warning message, got %#v", report.Warnings)
	}
}

func TestHostValidatorAddsBlockerWhenNodeClockSkewExceedsLimit(t *testing.T) {
	cluster := validPreflightCluster()
	cluster.Hosts = append(cluster.Hosts, cluster.Hosts[0])
	cluster.Hosts[1].Name = "node2"
	cluster.Hosts[1].Address = "10.0.0.2"
	cluster.Hosts[1].InternalAddress = "10.0.0.2"

	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					"date +%s": {stdout: "1000\n"},
				}),
			},
			"node2": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					internalAddressBoundCommand("10.0.0.2"): {stdout: "present\n"},
					"date +%s":                              {stdout: "1061\n"},
				}),
			},
		},
	}

	report := NewReport()
	validator := NewHostValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.Blockers) == 0 {
		t.Fatal("expected clock skew blocker, got none")
	}
	if !strings.Contains(report.Blockers[0].Message, "System clock skew across nodes") {
		t.Fatalf("expected clock skew blocker message, got %#v", report.Blockers)
	}
	lines := RenderLogLines(report)
	var output strings.Builder
	for _, line := range lines {
		output.WriteString(line.Text)
	}
	for _, want := range []string{"confirm reference node node1 has the correct time", "run on node2", "ssh 'root@10.0.0.1' date +%s", "&& sudo timedatectl set-ntp false", `sudo date -s "@${SERVER_EPOCH}"`, "disables automatic time synchronization"} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("rendered report missing %q", want)
		}
	}
}

func TestPrepareClockSyncGuidanceSSHSettings(t *testing.T) {
	for _, tt := range []struct {
		name, address, internal, user, want string
		port                                int
	}{
		{name: "defaults", address: "10.0.0.1", want: "ssh 'root@10.0.0.1' date +%s"},
		{name: "custom", address: "10.0.0.1", internal: "192.168.0.1", user: "admin", port: 2222, want: "ssh -p 2222 'admin@192.168.0.1' date +%s"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cluster := validPreflightCluster()
			cluster.Hosts[0].Address = tt.address
			cluster.Hosts[0].InternalAddress = tt.internal
			cluster.Hosts[0].User = tt.user
			cluster.Hosts[0].Port = tt.port
			cluster.Hosts = append(cluster.Hosts, v1alpha1.HostConfig{Name: "node2"})
			report := NewReport()
			NewHostValidator(cluster, nil).addClockSyncGuidance(report)
			if len(report.Infos) != 1 || !strings.Contains(report.Infos[0].Message, tt.want) {
				t.Fatalf("unexpected guidance: %#v", report.Infos)
			}
		})
	}
}

func TestHostValidatorAddsTimeSyncInspectionWarningWhenTimedatectlFails(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					"timedatectl show --property=NTPSynchronized --value 2>/dev/null": {err: errors.New("exit status 1")},
				}),
			},
		},
	}

	report := NewReport()
	validator := NewHostValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.Blockers) != 0 {
		t.Fatalf("expected no time sync inspection blocker, got %#v", report.Blockers)
	}
	if len(report.Warnings) == 0 {
		t.Fatal("expected time sync inspection warning, got none")
	}
	if !strings.Contains(report.Warnings[0].Message, "failed to inspect time synchronization status") {
		t.Fatalf("expected time sync inspection warning message, got %#v", report.Warnings)
	}
}

func TestHostValidatorAddsArchitectureBlockerWhenUnsupported(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					"uname -m": {stdout: "ppc64le\n"},
				}),
			},
		},
	}

	report := NewReport()
	validator := NewHostValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.Blockers) == 0 {
		t.Fatal("expected architecture blocker, got none")
	}
	if !strings.Contains(report.Blockers[0].Message, "Unsupported architecture") {
		t.Fatalf("expected architecture blocker message, got %#v", report.Blockers)
	}
}

func TestHostValidatorBlocksMixedWorkersWithoutMultiArch(t *testing.T) {
	cluster, manager := mixedArchitecturePreflightFixture()
	report := NewReport()

	if err := NewHostValidator(cluster, manager).Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if !hasFindingCode(report.Blockers, "cluster.arch.mixed_without_multiarch") {
		t.Fatalf("blockers = %#v, want mixed architecture finding", report.Blockers)
	}
}

func TestHostValidatorAllowsMixedWorkersWithMultiArch(t *testing.T) {
	cluster, manager := mixedArchitecturePreflightFixture()
	manager.connections["server-1"].results["uname -m"] = fakeCommandResult{stdout: "aarch64\n"}
	manager.connections["worker-arm"].results["uname -m"] = fakeCommandResult{stdout: "x86_64\n"}
	report := NewReport()

	if err := NewHostValidator(cluster, manager, true).Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if hasFindingCodePrefix(report.Blockers, "cluster.arch.") {
		t.Fatalf("blockers = %#v, want heterogeneous node architectures to pass", report.Blockers)
	}
}

func TestHostValidatorAllowsAMD64BootstrapWithMultiArch(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {alive: true, results: healthyPrepareCommands()},
		},
	}
	report := NewReport()

	if err := NewHostValidator(cluster, manager, true).Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if hasFindingCode(report.Blockers, "cluster.arch.bootstrap_requires_arm64") {
		t.Fatalf("blockers = %#v, did not want bootstrap architecture finding", report.Blockers)
	}
}

func TestHostValidatorAllowsMixedServersWithMultiArch(t *testing.T) {
	cluster, manager := mixedArchitecturePreflightFixture()
	cluster.RoleGroups.Etcd = []string{"server-1", "worker-arm"}
	report := NewReport()

	if err := NewHostValidator(cluster, manager, true).Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if hasFindingCodePrefix(report.Blockers, "cluster.arch.") {
		t.Fatalf("blockers = %#v, want mixed server architectures to pass", report.Blockers)
	}
}

func mixedArchitecturePreflightFixture() (*v1alpha1.Cluster, *fakeSSHManager) {
	cluster := validPreflightCluster()
	cluster.Hosts[0].Name = "server-1"
	cluster.RoleGroups.Master = []string{"server-1"}
	cluster.RoleGroups.Etcd = []string{"server-1"}
	cluster.Hosts = append(cluster.Hosts, v1alpha1.HostConfig{
		Name:            "worker-arm",
		Address:         "10.0.0.2",
		InternalAddress: "10.0.0.2",
		User:            "root",
		Password:        "secret",
	})
	cluster.RoleGroups.Worker = []string{"worker-arm"}

	serverCommands := withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
		"uname -m": {stdout: "x86_64\n"},
	})
	workerCommands := withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
		"uname -m":                              {stdout: "aarch64\n"},
		internalAddressBoundCommand("10.0.0.2"): {stdout: "present\n"},
	})

	return cluster, &fakeSSHManager{connections: map[string]*fakeSSHConnection{
		"server-1":   {alive: true, results: serverCommands},
		"worker-arm": {alive: true, results: workerCommands},
	}}
}

func TestHostValidatorAddsInternalAddressBlockerWhenAddressNotBound(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					internalAddressBoundCommand("10.0.0.1"): {stdout: "missing\n"},
				}),
			},
		},
	}

	report := NewReport()
	validator := NewHostValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.Blockers) == 0 {
		t.Fatal("expected internalAddress blocker, got none")
	}
	if !strings.Contains(report.Blockers[0].Message, "internalAddress 10.0.0.1 is not assigned") {
		t.Fatalf("expected internalAddress blocker message, got %#v", report.Blockers)
	}
}

func TestHostValidatorAddsRKE2VersionMismatchBlocker(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					rke2InstalledCommand: {stdout: "installed\n"},
					rke2VersionCommand:   {stdout: "rke2 version v1.30.4+rke2r1 (abc)\n"},
				}),
			},
		},
	}

	report := NewReport()
	validator := NewHostValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.Blockers) == 0 {
		t.Fatal("expected RKE2 version blocker, got none")
	}
	if !strings.Contains(report.Blockers[0].Message, "RKE2 version mismatch") {
		t.Fatalf("expected RKE2 mismatch blocker message, got %#v", report.Blockers)
	}
}

func TestHostValidatorAddsKubernetesServiceConflictBlocker(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					kubeletStatusCommand: {stdout: "active\n"},
				}),
			},
		},
	}

	report := NewReport()
	validator := NewHostValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.Blockers) == 0 {
		t.Fatal("expected Kubernetes service conflict blocker, got none")
	}
	if !strings.Contains(report.Blockers[0].Message, "detected active Kubernetes service kubelet") {
		t.Fatalf("expected Kubernetes service conflict message, got %#v", report.Blockers)
	}
}
