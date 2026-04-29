package preflight

import (
	"errors"
	"strings"
	"testing"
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

func TestHostValidatorAddsNTPBlockerWhenUnsynchronized(t *testing.T) {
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
	if len(report.Blockers) == 0 {
		t.Fatal("expected NTP blocker, got none")
	}
	if !strings.Contains(report.Blockers[0].Message, "System time not synchronized") {
		t.Fatalf("expected NTP blocker message, got %#v", report.Blockers)
	}
}

func TestHostValidatorAddsTimeSyncInspectionBlockerWhenTimedatectlFails(t *testing.T) {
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
	if len(report.Blockers) == 0 {
		t.Fatal("expected time sync inspection blocker, got none")
	}
	if !strings.Contains(report.Blockers[0].Message, "failed to inspect time synchronization status") {
		t.Fatalf("expected time sync inspection blocker message, got %#v", report.Blockers)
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
