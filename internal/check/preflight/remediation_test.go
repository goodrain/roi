package preflight

import (
	"strings"
	"testing"
)

func TestSystemSettingsValidatorAddsRemediableBlockerWhenSwapEnabled(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					swapSummaryCommand: {stdout: "/swapfile file 2G 0B -2\n"},
				}),
			},
		},
	}

	report := NewReport()
	validator := NewSystemSettingsValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.RemediableBlockers) == 0 {
		t.Fatal("expected remediable blocker, got none")
	}
	if !strings.Contains(report.RemediableBlockers[0].Message, "swap") {
		t.Fatalf("expected swap remediable blocker, got %#v", report.RemediableBlockers)
	}
}

func TestPrepareVerifierAddsVerificationFailureWhenLimitsConfigMissing(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					limitsConfiguredCommand: {stdout: "missing\n"},
				}),
			},
		},
	}

	report := NewReport()
	verifier := NewPrepareVerifier(cluster, manager)

	if err := verifier.Verify(report); err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if len(report.VerificationFailures) == 0 {
		t.Fatal("expected verification failure, got none")
	}
	if !strings.Contains(report.VerificationFailures[0].Message, "limits") {
		t.Fatalf("expected limits verification failure, got %#v", report.VerificationFailures)
	}
}

func TestSystemSettingsValidatorAddsRemediableBlockerWhenFirewallOrSELinuxActive(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					firewalldStatusCommand: {stdout: "active\n"},
					selinuxStatusCommand:   {stdout: "Enforcing\n"},
				}),
			},
		},
	}

	report := NewReport()
	validator := NewSystemSettingsValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.RemediableBlockers) < 2 {
		t.Fatalf("expected firewalld and SELinux remediable blockers, got %#v", report.RemediableBlockers)
	}
}

func TestPrepareVerifierAddsVerificationFailureWhenFirewallStillActive(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					firewalldStatusCommand: {stdout: "active\n"},
				}),
			},
		},
	}

	report := NewReport()
	verifier := NewPrepareVerifier(cluster, manager)

	if err := verifier.Verify(report); err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if len(report.VerificationFailures) == 0 {
		t.Fatal("expected firewalld verification failure, got none")
	}
	if !strings.Contains(report.VerificationFailures[0].Message, "firewalld") {
		t.Fatalf("expected firewalld verification failure, got %#v", report.VerificationFailures)
	}
}

func TestPrepareVerifierAddsVerificationFailureWhenSELinuxStillEnforcing(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					selinuxStatusCommand: {stdout: "Enforcing\n"},
				}),
			},
		},
	}

	report := NewReport()
	verifier := NewPrepareVerifier(cluster, manager)

	if err := verifier.Verify(report); err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if len(report.VerificationFailures) == 0 {
		t.Fatal("expected SELinux verification failure, got none")
	}
	if !strings.Contains(report.VerificationFailures[0].Message, "SELinux") {
		t.Fatalf("expected SELinux verification failure, got %#v", report.VerificationFailures)
	}
}

func TestPrepareVerifierAddsVerificationFailureWhenSysctlStillMissing(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					sysctlConfiguredCommand: {stdout: "missing\n"},
				}),
			},
		},
	}

	report := NewReport()
	verifier := NewPrepareVerifier(cluster, manager)

	if err := verifier.Verify(report); err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if len(report.VerificationFailures) == 0 {
		t.Fatal("expected sysctl verification failure, got none")
	}
	if !strings.Contains(report.VerificationFailures[0].Message, "sysctl") {
		t.Fatalf("expected sysctl verification failure, got %#v", report.VerificationFailures)
	}
}

func TestPrepareVerifierAddsVerificationFailureWhenModulesStillMissing(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					modulesConfiguredCommand: {stdout: "missing\n"},
				}),
			},
		},
	}

	report := NewReport()
	verifier := NewPrepareVerifier(cluster, manager)

	if err := verifier.Verify(report); err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if len(report.VerificationFailures) == 0 {
		t.Fatal("expected modules verification failure, got none")
	}
	if !strings.Contains(report.VerificationFailures[0].Message, "kernel module") {
		t.Fatalf("expected modules verification failure, got %#v", report.VerificationFailures)
	}
}
