package preflight

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/optimize"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const (
	firewalldStatusCommand   = "systemctl is-active firewalld 2>/dev/null || echo inactive"
	ufwStatusCommand         = "ufw status 2>/dev/null | head -1 || echo inactive"
	selinuxStatusCommand     = "getenforce 2>/dev/null || echo 'Not installed'"
	sysctlConfiguredCommand  = "grep -q 'Rainbond System Optimization' /etc/sysctl.conf && echo configured || echo missing"
	modulesConfiguredCommand = "test -f /etc/modules-load.d/rainbond.conf && echo exists || echo missing"
	limitsConfiguredCommand  = "test -f /etc/security/limits.d/rainbond.conf && echo exists || echo missing"
	swapSummaryCommand       = "swapon --noheadings --summary"

	networkManagerCanalUnmanagedDevices  = "unmanaged-devices=interface-name:flannel*;interface-name:cali*;interface-name:tunl*;interface-name:vxlan.calico;interface-name:vxlan-v6.calico;interface-name:wireguard.cali;interface-name:wg-v6.cali"
	networkManagerPresentCommand         = "systemctl cat NetworkManager.service >/dev/null 2>&1 && echo present || echo missing"
	networkManagerCanalConfiguredCommand = "test -f /etc/NetworkManager/conf.d/rke2-canal.conf && grep -Fqx '" +
		networkManagerCanalUnmanagedDevices +
		"' /etc/NetworkManager/conf.d/rke2-canal.conf && echo configured || echo missing"
	nmCloudSetupUnitsCommand = `for unit in nm-cloud-setup.service nm-cloud-setup.timer; do if systemctl cat "$unit" >/dev/null 2>&1; then enabled=$(systemctl is-enabled "$unit" 2>/dev/null || true); active=$(systemctl is-active "$unit" 2>/dev/null || true); printf '%s enabled=%s active=%s\n' "$unit" "${enabled:-unknown}" "${active:-unknown}"; fi; done`
)

// SystemSettingsValidator detects safe-to-remediate host settings.
type SystemSettingsValidator struct {
	cluster    *v1alpha1.Cluster
	sshManager scope.SSHManager
}

// NewSystemSettingsValidator creates a validator for remediable system settings.
func NewSystemSettingsValidator(cluster *v1alpha1.Cluster, sshManager scope.SSHManager) *SystemSettingsValidator {
	return &SystemSettingsValidator{
		cluster:    cluster,
		sshManager: sshManager,
	}
}

// Name returns the validator name.
func (v *SystemSettingsValidator) Name() string {
	return "system-settings"
}

// Validate adds remediable blockers for system settings ROI can fix.
func (v *SystemSettingsValidator) Validate(report *Report) error {
	if v == nil || v.cluster == nil || v.sshManager == nil {
		return nil
	}

	for i := range v.cluster.Hosts {
		host := &v.cluster.Hosts[i]
		conn, err := v.sshManager.Connect(host)
		if err != nil {
			report.AddBlocker("host.connect.failed", host.Name, fmt.Sprintf("failed to connect to %s for system settings validation: %v", host.Name, err))
			continue
		}

		if err := v.checkSwap(conn, host.Name, report); err != nil {
			return err
		}
		if err := v.checkFirewall(conn, host.Name, report); err != nil {
			return err
		}
		if err := v.checkSELinux(conn, host.Name, report); err != nil {
			return err
		}
		if err := v.checkConfiguredFile(conn, host.Name, sysctlConfiguredCommand, "system sysctl configuration is missing", "host.sysctl.missing", report); err != nil {
			return err
		}
		if err := v.checkConfiguredFile(conn, host.Name, modulesConfiguredCommand, "kernel module autoload configuration is missing", "host.modules.missing", report); err != nil {
			return err
		}
		if err := v.checkConfiguredFile(conn, host.Name, limitsConfiguredCommand, "system limits configuration is missing", "host.limits.missing", report); err != nil {
			return err
		}
		if err := v.checkNetworkManager(conn, host.Name, report); err != nil {
			return err
		}
	}

	return nil
}

func (v *SystemSettingsValidator) checkSwap(conn scope.SSHConnection, hostName string, report *Report) error {
	stdout, _, err := conn.RunCommand(swapSummaryCommand)
	if err != nil {
		return err
	}
	if strings.TrimSpace(stdout) != "" {
		report.AddRemediableBlocker("host.swap.enabled", hostName, "swap is enabled and must be disabled before installation")
	}
	return nil
}

func (v *SystemSettingsValidator) checkFirewall(conn scope.SSHConnection, hostName string, report *Report) error {
	stdout, _, err := conn.RunCommand(firewalldStatusCommand)
	if err != nil {
		return err
	}
	if strings.TrimSpace(stdout) == "active" {
		report.AddRemediableBlocker("host.firewalld.active", hostName, "firewalld is active and should be disabled before installation")
	}

	stdout, _, err = conn.RunCommand(ufwStatusCommand)
	if err != nil {
		return err
	}
	if strings.EqualFold(strings.TrimSpace(stdout), "Status: active") {
		report.AddRemediableBlocker("host.ufw.active", hostName, "ufw is active and should be disabled before installation")
	}

	return nil
}

func (v *SystemSettingsValidator) checkSELinux(conn scope.SSHConnection, hostName string, report *Report) error {
	stdout, _, err := conn.RunCommand(selinuxStatusCommand)
	if err != nil {
		return err
	}
	if strings.TrimSpace(stdout) == "Enforcing" {
		report.AddRemediableBlocker("host.selinux.enforcing", hostName, "SELinux is Enforcing and should be set to Permissive or Disabled before installation")
	}
	return nil
}

func (v *SystemSettingsValidator) checkConfiguredFile(conn scope.SSHConnection, hostName, cmd, message, code string, report *Report) error {
	stdout, _, err := conn.RunCommand(cmd)
	if err != nil {
		return err
	}
	if value := strings.TrimSpace(stdout); value != "configured" && value != "exists" {
		report.AddRemediableBlocker(code, hostName, message)
	}
	return nil
}

func (v *SystemSettingsValidator) checkNetworkManager(conn scope.SSHConnection, hostName string, report *Report) error {
	stdout, _, err := conn.RunCommand(networkManagerPresentCommand)
	if err != nil {
		return err
	}
	if strings.TrimSpace(stdout) != "present" {
		return nil
	}

	needsRemediation := false
	stdout, _, err = conn.RunCommand(networkManagerCanalConfiguredCommand)
	if err != nil {
		return err
	}
	if strings.TrimSpace(stdout) != "configured" {
		needsRemediation = true
		report.AddRemediableBlocker(
			"host.networkmanager.rke2_canal.missing",
			hostName,
			"NetworkManager RKE2 canal unmanaged-devices configuration is missing",
		)
	}

	stdout, _, err = conn.RunCommand(nmCloudSetupUnitsCommand)
	if err != nil {
		return err
	}
	if nmCloudSetupNeedsDisable(stdout) {
		needsRemediation = true
		report.AddRemediableBlocker(
			"host.networkmanager.nm_cloud_setup.enabled",
			hostName,
			"NetworkManager nm-cloud-setup units are enabled or active and can interfere with CNI routes",
		)
	}

	if !needsRemediation {
		return nil
	}

	stdout, _, err = conn.RunCommand(rke2InstalledCommand)
	if err != nil {
		return err
	}
	if strings.TrimSpace(stdout) == "installed" {
		report.AddWarning(
			"host.networkmanager.reboot_required",
			hostName,
			"NetworkManager configuration changed on a node with RKE2 already installed; reboot the node after prepare for the CNI routes to apply reliably",
		)
	}

	return nil
}

func nmCloudSetupNeedsDisable(output string) bool {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.Contains(line, "enabled=enabled") || strings.Contains(line, "active=active") || strings.Contains(line, "active=activating") {
			return true
		}
	}
	return false
}

// SafeOptimizeRemediator applies only the supported prepare remediation steps.
type SafeOptimizeRemediator struct {
	cluster    *v1alpha1.Cluster
	sshManager scope.SSHManager
}

// NewSafeOptimizeRemediator creates a remediator backed by optimize service.
func NewSafeOptimizeRemediator(cluster *v1alpha1.Cluster, sshManager scope.SSHManager) *SafeOptimizeRemediator {
	return &SafeOptimizeRemediator{
		cluster:    cluster,
		sshManager: sshManager,
	}
}

// Name returns the remediator name.
func (r *SafeOptimizeRemediator) Name() string {
	return "safe-optimize"
}

// Remediate applies safe automatic fixes and records them.
func (r *SafeOptimizeRemediator) Remediate(report *Report) error {
	if r == nil || r.cluster == nil || r.sshManager == nil {
		return nil
	}
	if len(report.RemediableBlockers) == 0 {
		return nil
	}

	service := optimize.NewService(r.cluster, r.sshManager)
	if err := service.PrepareRemediateAll(); err != nil {
		return err
	}

	for _, finding := range report.RemediableBlockers {
		report.AddAutoRemediated(finding.Code, finding.Host, finding.Message)
	}
	report.RemediableBlockers = nil

	return nil
}

// PrepareVerifier verifies that supported automatic remediation actually landed.
type PrepareVerifier struct {
	cluster    *v1alpha1.Cluster
	sshManager scope.SSHManager
}

// NewPrepareVerifier creates a verifier for prepare remediation.
func NewPrepareVerifier(cluster *v1alpha1.Cluster, sshManager scope.SSHManager) *PrepareVerifier {
	return &PrepareVerifier{
		cluster:    cluster,
		sshManager: sshManager,
	}
}

// Name returns the verifier name.
func (v *PrepareVerifier) Name() string {
	return "prepare-verify"
}

// Verify checks swap/firewall/selinux/sysctl/modules/limits after remediation.
func (v *PrepareVerifier) Verify(report *Report) error {
	if v == nil || v.cluster == nil || v.sshManager == nil {
		return nil
	}

	for i := range v.cluster.Hosts {
		host := &v.cluster.Hosts[i]
		conn, err := v.sshManager.Connect(host)
		if err != nil {
			report.AddVerificationFailure("verify.connect.failed", host.Name, fmt.Sprintf("failed to connect to %s during verification: %v", host.Name, err))
			continue
		}

		stdout, _, err := conn.RunCommand(swapSummaryCommand)
		if err != nil {
			return err
		}
		if strings.TrimSpace(stdout) != "" {
			report.AddVerificationFailure("verify.swap.enabled", host.Name, "swap is still enabled after remediation")
		}

		stdout, _, err = conn.RunCommand(firewalldStatusCommand)
		if err != nil {
			return err
		}
		if strings.TrimSpace(stdout) == "active" {
			report.AddVerificationFailure("verify.firewalld.active", host.Name, "firewalld is still active after remediation")
		}

		stdout, _, err = conn.RunCommand(ufwStatusCommand)
		if err != nil {
			return err
		}
		if strings.EqualFold(strings.TrimSpace(stdout), "Status: active") {
			report.AddVerificationFailure("verify.ufw.active", host.Name, "ufw is still active after remediation")
		}

		stdout, _, err = conn.RunCommand(selinuxStatusCommand)
		if err != nil {
			return err
		}
		if strings.TrimSpace(stdout) == "Enforcing" {
			report.AddVerificationFailure("verify.selinux.enforcing", host.Name, "SELinux is still Enforcing after remediation")
		}

		if err := v.checkConfigured(conn, host.Name, sysctlConfiguredCommand, "verify.sysctl.missing", "sysctl configuration is still missing after remediation", report); err != nil {
			return err
		}
		if err := v.checkConfigured(conn, host.Name, modulesConfiguredCommand, "verify.modules.missing", "kernel module autoload configuration is still missing after remediation", report); err != nil {
			return err
		}
		if err := v.checkConfigured(conn, host.Name, limitsConfiguredCommand, "verify.limits.missing", "limits configuration is still missing after remediation", report); err != nil {
			return err
		}
		if err := v.verifyNetworkManager(conn, host.Name, report); err != nil {
			return err
		}
	}

	return nil
}

func (v *PrepareVerifier) checkConfigured(conn scope.SSHConnection, hostName, cmd, code, message string, report *Report) error {
	stdout, _, err := conn.RunCommand(cmd)
	if err != nil {
		return err
	}
	if value := strings.TrimSpace(stdout); value != "configured" && value != "exists" {
		report.AddVerificationFailure(code, hostName, message)
	}
	return nil
}

func (v *PrepareVerifier) verifyNetworkManager(conn scope.SSHConnection, hostName string, report *Report) error {
	stdout, _, err := conn.RunCommand(networkManagerPresentCommand)
	if err != nil {
		return err
	}
	if strings.TrimSpace(stdout) != "present" {
		return nil
	}

	stdout, _, err = conn.RunCommand(networkManagerCanalConfiguredCommand)
	if err != nil {
		return err
	}
	if strings.TrimSpace(stdout) != "configured" {
		report.AddVerificationFailure(
			"verify.networkmanager.rke2_canal.missing",
			hostName,
			"NetworkManager RKE2 canal unmanaged-devices configuration is still missing after remediation",
		)
	}

	stdout, _, err = conn.RunCommand(nmCloudSetupUnitsCommand)
	if err != nil {
		return err
	}
	if nmCloudSetupNeedsDisable(stdout) {
		report.AddVerificationFailure(
			"verify.networkmanager.nm_cloud_setup.enabled",
			hostName,
			"NetworkManager nm-cloud-setup units are still enabled or active after remediation",
		)
	}

	return nil
}
