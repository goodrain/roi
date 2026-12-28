package preflight

import (
	"errors"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/internal/optimize"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/options"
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

func TestRunnerConfiguresAppArmorUnconfinedDuringPrepare(t *testing.T) {
	logger.InitForTest()

	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					optimize.InspectAppArmorCommand: {
						stdout: "knob=1\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=none\nboot_source=\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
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
	if !hasFindingCode(report.AutoRemediated, "host.apparmor.unprivileged_unconfined.restricted") {
		t.Fatalf("expected AppArmor auto-remediation, got %#v", report.AutoRemediated)
	}
	if !hasFindingCode(report.Warnings, "host.apparmor.pods_restart_required") {
		t.Fatalf("expected pod restart warning on already-installed RKE2 node, got %#v", report.Warnings)
	}
	if len(report.VerificationFailures) != 0 {
		t.Fatalf("expected clean verification, got %#v", report.VerificationFailures)
	}
}

func TestSystemSettingsValidatorSkipsAppArmorOnPureNFSNodeAndNFSStage(t *testing.T) {
	cluster := validPreflightCluster()
	cluster.Hosts = append(cluster.Hosts, v1alpha1.HostConfig{
		Name:            "nfs1",
		Address:         "10.0.0.2",
		InternalAddress: "10.0.0.2",
		User:            "root",
		Password:        "secret",
	})
	cluster.RoleGroups.NFSServer = []string{"nfs1"}

	// Note: nfs1 intentionally omits InspectAppArmorCommand; calling it would fail the test.
	nfsCommands := healthyPrepareCommands()
	delete(nfsCommands, optimize.InspectAppArmorCommand)

	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {alive: true, results: healthyPrepareCommands()},
			"nfs1":  {alive: true, results: nfsCommands},
		},
	}

	report := NewReport()
	if err := NewSystemSettingsValidator(cluster, manager).Validate(report); err != nil {
		t.Fatalf("Validate() error = %v (expected pure NFS node to skip AppArmor check)", err)
	}

	// Stage nfs only should also skip AppArmor on node1 even if knob=1.
	node1NoAppArmor := healthyPrepareCommands()
	delete(node1NoAppArmor, optimize.InspectAppArmorCommand)
	manager2 := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {alive: true, results: node1NoAppArmor},
		},
	}
	runner := NewRunner(&scope.ClusterScope{
		Cluster:    validPreflightCluster(),
		SSHManager: manager2,
		Options:    &options.InstallOptions{PhaseControl: &options.PhaseControl{Enabled: []string{"prepare", "nfs"}}},
	})
	rep2 := NewReport()
	if err := runner.Validate(rep2); err != nil {
		t.Fatalf("Validate() on --stage nfs failed: %v", err)
	}
}

func TestSystemSettingsValidatorBlocksOnAppArmorOverrideConflict(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					optimize.InspectAppArmorCommand: {
						stdout: "knob=1\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=1\nboot_source=/etc/sysctl.d/99-z-hardening.conf\nboot_conflict=/etc/sysctl.d/99-z-hardening.conf:1\nrun_conflict=\nprocps_conflict=\n",
					},
				}),
			},
		},
	}

	report := NewReport()
	if err := NewSystemSettingsValidator(cluster, manager).Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if !hasFindingCode(report.Blockers, "host.apparmor.unprivileged_unconfined.override_conflict") {
		t.Fatalf("expected hard blocker for override conflict, got blockers=%#v", report.Blockers)
	}
}

func TestSystemSettingsValidatorWarnsWhenAppArmorZeroNotPersisted(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					optimize.InspectAppArmorCommand: {
						stdout: "knob=0\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=none\nboot_source=\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
					},
				}),
			},
		},
	}

	report := NewReport()
	if err := NewSystemSettingsValidator(cluster, manager).Validate(report); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if len(report.Blockers) != 0 || len(report.RemediableBlockers) != 0 {
		t.Fatalf("expected warning only when knob=0 not persisted, got blockers=%#v remediable=%#v", report.Blockers, report.RemediableBlockers)
	}
	if !hasFindingCode(report.Warnings, "host.apparmor.unprivileged_unconfined.not_persisted") {
		t.Fatalf("expected not_persisted warning, got warnings=%#v", report.Warnings)
	}
}

func TestPrepareVerifierStripsAutoRemediatedWhenAppArmorVerificationFails(t *testing.T) {
	cluster := validPreflightCluster()
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"node1": {
				alive: true,
				results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
					optimize.InspectAppArmorCommand: {
						stdout: "knob=1\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=none\nboot_source=\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
					},
				}),
			},
		},
	}

	report := NewReport()
	report.AddAutoRemediated("host.apparmor.unprivileged_unconfined.restricted", "node1", "pending verify")
	if err := NewPrepareVerifier(cluster, manager).Verify(report); err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if !hasFindingCode(report.VerificationFailures, "verify.apparmor.unprivileged_unconfined.restricted") {
		t.Fatalf("expected verification failure, got %#v", report.VerificationFailures)
	}
	if hasFindingCode(report.AutoRemediated, "host.apparmor.unprivileged_unconfined.restricted") {
		t.Fatalf("failed AppArmor remediation should not remain in AutoRemediated: %#v", report.AutoRemediated)
	}
}

func TestRunnerSucceedsFirstTimeWhenSysctlPAlreadyResolvesAdminPersistedZero(t *testing.T) {
	logger.InitForTest()

	cluster := validPreflightCluster()
	conn := &fakeSSHConnection{
		alive: true,
		results: withCommandOverrides(healthyPrepareCommands(), map[string]fakeCommandResult{
			optimize.InspectAppArmorCommand: {
				stdout: "knob=1\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=0\nboot_source=/etc/sysctl.d/99-sysctl.conf\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
			},
			"grep -q 'Rainbond System Optimization' /etc/sysctl.conf": {err: errMissingForTest},
			sysctlConfiguredCommand:                                   {stdout: "missing\n"},
		}),
		onSysctlP: func(c *fakeSSHConnection) {
			// Generic sysctl -p applies admin's existing 99-sysctl.conf = 0 before AppArmor step runs.
			c.results[optimize.InspectAppArmorCommand] = fakeCommandResult{
				stdout: "knob=0\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=0\nboot_source=/etc/sysctl.d/99-sysctl.conf\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
			}
		},
	}
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{"node1": conn},
	}

	report, err := withHealthyDiskIO(t, NewRunner(&scope.ClusterScope{Cluster: cluster, SSHManager: manager})).Run()
	if err != nil {
		t.Fatalf("Run() error = %v, want first-run success when sysctl -p resolved admin's persisted 0 (report=%#v)", err, report)
	}
	if len(report.VerificationFailures) != 0 {
		t.Fatalf("unexpected verification failures: %#v", report.VerificationFailures)
	}
	if !hasFindingCode(report.Infos, "host.apparmor.unprivileged_unconfined.already_resolved") {
		t.Fatalf("expected already_resolved info finding, got infos=%#v auto=%#v", report.Infos, report.AutoRemediated)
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
