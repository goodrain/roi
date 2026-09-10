package preflight

import (
	"errors"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

var errMissingForTest = errors.New("missing")

const (
	networkManagerPresentCommandForTest         = "systemctl cat NetworkManager.service >/dev/null 2>&1 && echo present || echo missing"
	networkManagerCanalConfiguredCommandForTest = "test -f /etc/NetworkManager/conf.d/rke2-canal.conf && grep -Fqx 'unmanaged-devices=interface-name:flannel*;interface-name:cali*;interface-name:tunl*;interface-name:vxlan.calico;interface-name:vxlan-v6.calico;interface-name:wireguard.cali;interface-name:wg-v6.cali' /etc/NetworkManager/conf.d/rke2-canal.conf && echo configured || echo missing"
	nmCloudSetupUnitsCommandForTest             = `for unit in nm-cloud-setup.service nm-cloud-setup.timer; do if systemctl cat "$unit" >/dev/null 2>&1; then enabled=$(systemctl is-enabled "$unit" 2>/dev/null || true); active=$(systemctl is-active "$unit" 2>/dev/null || true); printf '%s enabled=%s active=%s\n' "$unit" "${enabled:-unknown}" "${active:-unknown}"; fi; done`
)

func TestRunnerConfiguresNetworkManagerForRKE2CanalDuringPrepare(t *testing.T) {
	logger.InitForTest()

	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					networkManagerPresentCommandForTest:         {stdout: "present\n"},
					networkManagerCanalConfiguredCommandForTest: {stdout: "missing\n"},
					nmCloudSetupUnitsCommandForTest: {
						stdout: "nm-cloud-setup.service enabled=enabled active=active\nnm-cloud-setup.timer enabled=enabled active=active\n",
					},
					rke2InstalledCommand: {stdout: "installed\n"},
				}),
			},
		},
	}

	report, err := withHealthyDiskIO(t, NewRunner(&scope.ClusterScope{Cluster: cluster, SSHManager: manager})).Run()
	if err != nil {
		t.Fatalf("Run() error = %v, report = %#v", err, report)
	}
	if !hasFindingCode(report.AutoRemediated, "host.networkmanager.rke2_canal.missing") {
		t.Fatalf("expected NetworkManager canal config auto-remediation, got %#v", report.AutoRemediated)
	}
	if !hasFindingCode(report.AutoRemediated, "host.networkmanager.nm_cloud_setup.enabled") {
		t.Fatalf("expected nm-cloud-setup auto-remediation, got %#v", report.AutoRemediated)
	}
	if !hasFindingMessage(report.Warnings, "reboot") {
		t.Fatalf("expected reboot warning for already-installed RKE2 node, got %#v", report.Warnings)
	}
	if len(report.VerificationFailures) != 0 {
		t.Fatalf("expected NetworkManager remediation to verify cleanly, got %#v", report.VerificationFailures)
	}
}

func TestRunnerRemediatesSystemOptimizationWithoutValidationFindings(t *testing.T) {
	logger.InitForTest()

	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					sysctlConfiguredCommand:                                   {stdout: "missing\n"},
					modulesConfiguredCommand:                                  {stdout: "missing\n"},
					limitsConfiguredCommand:                                   {stdout: "missing\n"},
					"grep -q 'Rainbond System Optimization' /etc/sysctl.conf": {err: errMissingForTest},
				}),
			},
		},
	}

	report, err := withHealthyDiskIO(t, NewRunner(&scope.ClusterScope{Cluster: cluster, SSHManager: manager})).Run()
	if err != nil {
		t.Fatalf("Run() error = %v, report = %#v", err, report)
	}
	if hasFindingCode(report.RemediableBlockers, "host.sysctl.missing") ||
		hasFindingCode(report.RemediableBlockers, "host.modules.missing") ||
		hasFindingCode(report.RemediableBlockers, "host.limits.missing") {
		t.Fatalf("system optimization should not be reported as validation findings, got %#v", report.RemediableBlockers)
	}
	if len(report.VerificationFailures) != 0 {
		t.Fatalf("expected system optimization remediation to verify cleanly, got %#v", report.VerificationFailures)
	}
}

func TestSystemSettingsValidatorDoesNotReportSystemOptimizationAsValidationFinding(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					sysctlConfiguredCommand:                                   {stdout: "missing\n"},
					modulesConfiguredCommand:                                  {stdout: "missing\n"},
					limitsConfiguredCommand:                                   {stdout: "missing\n"},
					"grep -q 'Rainbond System Optimization' /etc/sysctl.conf": {err: errMissingForTest},
				}),
			},
		},
	}

	report := NewReport()
	validator := NewSystemSettingsValidator(cluster, manager)

	if err := validator.Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	for _, code := range []string{"host.sysctl.missing", "host.modules.missing", "host.limits.missing"} {
		if hasFindingCode(report.RemediableBlockers, code) {
			t.Fatalf("Validate() should not report %s, got %#v", code, report.RemediableBlockers)
		}
	}
}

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
