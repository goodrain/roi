package preflight

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const (
	rke2InstalledCommand = "command -v rke2 >/dev/null 2>&1 && echo installed || echo missing"
	rke2VersionCommand   = "rke2 --version 2>/dev/null | head -1"
	kubeletStatusCommand = "systemctl is-active kubelet 2>/dev/null || echo inactive"
)

var conflictingKubernetesServices = []string{
	"kubelet",
	"kube-apiserver",
	"kube-controller-manager",
	"kube-scheduler",
	"etcd",
}

// HostValidator validates host-level preconditions over SSH.
type HostValidator struct {
	cluster    *v1alpha1.Cluster
	sshManager scope.SSHManager
}

// NewHostValidator creates a host validator.
func NewHostValidator(cluster *v1alpha1.Cluster, sshManager scope.SSHManager) *HostValidator {
	return &HostValidator{
		cluster:    cluster,
		sshManager: sshManager,
	}
}

// Name returns the validator name.
func (v *HostValidator) Name() string {
	return "host"
}

// Validate validates each host for blocking prepare requirements.
func (v *HostValidator) Validate(report *Report) error {
	if v == nil || v.cluster == nil || v.sshManager == nil {
		return nil
	}

	for i := range v.cluster.Hosts {
		host := &v.cluster.Hosts[i]
		conn, err := v.sshManager.Connect(host)
		if err != nil {
			report.AddBlocker("host.connect.failed", host.Name, fmt.Sprintf("failed to connect to %s: %v", host.Name, err))
			continue
		}
		if !conn.IsAlive() {
			report.AddBlocker("host.connect.dead", host.Name, fmt.Sprintf("connection to %s is not alive", host.Name))
			continue
		}

		if err := v.checkArchitecture(conn, host.Name, report); err != nil {
			return err
		}
		if err := v.checkInternalAddressBinding(conn, host.Name, host.InternalAddress, report); err != nil {
			return err
		}
		if err := v.checkKernel(conn, host.Name, report); err != nil {
			return err
		}
		if err := v.checkSystemd(conn, host.Name, report); err != nil {
			return err
		}
		if err := v.checkTimeSync(conn, host.Name, report); err != nil {
			return err
		}
		if err := v.checkDNS(conn, host.Name, report); err != nil {
			return err
		}
		if err := v.checkExistingKubernetesState(conn, host.Name, report); err != nil {
			return err
		}
	}

	return nil
}

func (v *HostValidator) checkInternalAddressBinding(conn scope.SSHConnection, hostName, internalAddress string, report *Report) error {
	if strings.TrimSpace(internalAddress) == "" {
		return nil
	}

	cmd := fmt.Sprintf("ip -o addr show | grep -F -w '%s' >/dev/null && echo present || echo missing", internalAddress)
	stdout, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		addHostInspectionBlocker(
			report,
			"host.internal_address.inspect_failed",
			hostName,
			fmt.Sprintf("failed to inspect whether internalAddress %s is bound to a local interface", internalAddress),
			stderr,
			err,
		)
		return nil
	}

	if strings.TrimSpace(stdout) != "present" {
		report.AddBlocker("host.internal_address.unbound", hostName, fmt.Sprintf("internalAddress %s is not assigned to any local network interface", internalAddress))
	}

	return nil
}

func (v *HostValidator) checkArchitecture(conn scope.SSHConnection, hostName string, report *Report) error {
	stdout, stderr, err := conn.RunCommand("uname -m")
	if err != nil {
		addHostInspectionBlocker(report, "host.arch.inspect_failed", hostName, "failed to detect architecture", stderr, err)
		return nil
	}

	arch := strings.TrimSpace(stdout)
	switch arch {
	case "x86_64", "amd64", "aarch64", "arm64":
		return nil
	default:
		report.AddBlocker("host.arch.unsupported", hostName, fmt.Sprintf("Unsupported architecture: %s (only x86_64/amd64 and aarch64/arm64 are supported)", arch))
		return nil
	}
}

func (v *HostValidator) checkKernel(conn scope.SSHConnection, hostName string, report *Report) error {
	stdout, stderr, err := conn.RunCommand("uname -r")
	if err != nil {
		addHostInspectionBlocker(report, "host.kernel.inspect_failed", hostName, "failed to detect kernel version", stderr, err)
		return nil
	}

	kernel := strings.TrimSpace(stdout)
	re := regexp.MustCompile(`^(\d+)\.(\d+)`)
	matches := re.FindStringSubmatch(kernel)
	if len(matches) < 3 {
		report.AddBlocker("host.kernel.unparseable", hostName, fmt.Sprintf("Kernel version could not be parsed: %s", kernel))
		return nil
	}

	major, _ := strconv.Atoi(matches[1])
	minor, _ := strconv.Atoi(matches[2])
	if major < 4 || (major == 4 && minor < 15) {
		report.AddBlocker("host.kernel.unsupported", hostName, fmt.Sprintf("Kernel version too old: %s (minimum required: 4.15)", kernel))
	}

	return nil
}

func (v *HostValidator) checkSystemd(conn scope.SSHConnection, hostName string, report *Report) error {
	if _, _, err := conn.RunCommand("systemctl --version"); err != nil {
		report.AddBlocker("host.systemd.unavailable", hostName, "systemd is required but not available")
	}
	return nil
}

func (v *HostValidator) checkTimeSync(conn scope.SSHConnection, hostName string, report *Report) error {
	stdout, stderr, err := conn.RunCommand("timedatectl show --property=NTPSynchronized --value 2>/dev/null")
	if err != nil {
		addHostInspectionBlocker(report, "host.ntp.inspect_failed", hostName, "failed to inspect time synchronization status", stderr, err)
		return nil
	}

	if strings.TrimSpace(stdout) != "yes" {
		report.AddBlocker("host.ntp.unsynchronized", hostName, "System time not synchronized, may cause certificate validation failures")
	}

	return nil
}

func (v *HostValidator) checkDNS(conn scope.SSHConnection, hostName string, report *Report) error {
	stdout, stderr, err := conn.RunCommand("test -f /etc/resolv.conf && cat /etc/resolv.conf")
	if err != nil {
		addHostInspectionBlocker(report, "host.dns.inspect_failed", hostName, "failed to inspect DNS configuration from /etc/resolv.conf", stderr, err)
		return nil
	}

	content := strings.TrimSpace(stdout)
	if content == "" {
		report.AddBlocker("host.dns.empty", hostName, "DNS configuration file /etc/resolv.conf is empty - CoreDNS will fail to start. Please configure at least one nameserver")
		return nil
	}

	lines := strings.Split(content, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "nameserver") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				return nil
			}
		}
	}

	report.AddBlocker("host.dns.missing", hostName, "No nameserver found in /etc/resolv.conf - CoreDNS will fail to start. Please add at least one 'nameserver' entry")
	return nil
}

func (v *HostValidator) checkExistingKubernetesState(conn scope.SSHConnection, hostName string, report *Report) error {
	stdout, stderr, err := conn.RunCommand(rke2InstalledCommand)
	if err != nil {
		addHostInspectionBlocker(report, "host.rke2.inspect_failed", hostName, "failed to inspect whether RKE2 is already installed", stderr, err)
		return nil
	}
	rke2Installed := strings.TrimSpace(stdout) == "installed"

	if rke2Installed {
		versionOut, stderr, err := conn.RunCommand(rke2VersionCommand)
		if err != nil {
			addHostInspectionBlocker(report, "host.rke2.version.inspect_failed", hostName, "failed to inspect installed RKE2 version", stderr, err)
			return nil
		}
		installedVersion := strings.TrimSpace(versionOut)
		if installedVersion != "" && !strings.Contains(installedVersion, v.cluster.Kubernetes.Version) {
			report.AddBlocker("host.rke2.version_mismatch", hostName, fmt.Sprintf("RKE2 version mismatch: installed=%s, expected=%s", installedVersion, v.cluster.Kubernetes.Version))
			return nil
		}
	}

	for _, serviceName := range conflictingKubernetesServices {
		statusCmd := kubernetesServiceStatusCommand(serviceName)
		stdout, stderr, err = conn.RunCommand(statusCmd)
		if err != nil {
			addHostInspectionBlocker(
				report,
				"host.kubernetes_service.inspect_failed",
				hostName,
				fmt.Sprintf("failed to inspect Kubernetes service state for %s", serviceName),
				stderr,
				err,
			)
			return nil
		}
		if strings.TrimSpace(stdout) == "active" {
			report.AddBlocker("host.kubernetes_service.conflict", hostName, fmt.Sprintf("detected active Kubernetes service %s on this host; uninstall non-RKE2 Kubernetes services before installation", serviceName))
		}
	}

	return nil
}

func addHostInspectionBlocker(report *Report, code, hostName, message, stderr string, err error) {
	if report == nil {
		return
	}

	detail := err.Error()
	if trimmed := strings.TrimSpace(stderr); trimmed != "" {
		detail = fmt.Sprintf("%s: %s", detail, trimmed)
	}

	report.AddBlocker(code, hostName, fmt.Sprintf("%s: %s", message, detail))
}

func kubernetesServiceStatusCommand(serviceName string) string {
	return fmt.Sprintf("systemctl is-active %s 2>/dev/null || echo inactive", serviceName)
}
