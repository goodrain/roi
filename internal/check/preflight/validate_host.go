package preflight

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/check/architecture"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const (
	rke2InstalledCommand = "command -v rke2 >/dev/null 2>&1 && echo installed || echo missing"
	rke2VersionCommand   = "rke2 --version 2>/dev/null | head -1"
	kubeletStatusCommand = "systemctl is-active kubelet 2>/dev/null || echo inactive"
	hostEpochCommand     = "date +%s"

	maxAllowedClockSkewSeconds int64 = 60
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
	multiArch  bool
}

type hostClockFact struct {
	host  string
	epoch int64
}

type hostConnection struct {
	host string
	conn scope.SSHConnection
}

// NewHostValidator creates a host validator.
func NewHostValidator(cluster *v1alpha1.Cluster, sshManager scope.SSHManager, multiArch ...bool) *HostValidator {
	validator := &HostValidator{
		cluster:    cluster,
		sshManager: sshManager,
	}
	if len(multiArch) > 0 {
		validator.multiArch = multiArch[0]
	}
	return validator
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

	hostConnections := make([]hostConnection, 0, len(v.cluster.Hosts))
	architectureFacts := make([]architecture.NodeFact, 0, len(v.cluster.Hosts))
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
		hostConnections = append(hostConnections, hostConnection{host: host.Name, conn: conn})

		arch, err := v.checkArchitecture(conn, host.Name, report)
		if err != nil {
			return err
		}
		if arch != "" {
			architectureFacts = append(architectureFacts, architecture.NodeFact{
				Name: host.Name,
				Arch: arch,
			})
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

	if err := architecture.Validate(architectureFacts, v.multiArch); err != nil {
		if err := addArchitecturePolicyBlocker(report, err); err != nil {
			return err
		}
	}
	if err := v.checkClockSkew(hostConnections, report); err != nil {
		return err
	}
	return nil
}

func addArchitecturePolicyBlocker(report *Report, err error) error {
	var policyErr *architecture.PolicyError
	if !errors.As(err, &policyErr) {
		return err
	}
	report.AddBlocker(policyErr.Code, "prepare", policyErr.Message)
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

func (v *HostValidator) checkArchitecture(conn scope.SSHConnection, hostName string, report *Report) (string, error) {
	stdout, stderr, err := conn.RunCommand("uname -m")
	if err != nil {
		addHostInspectionBlocker(report, "host.arch.inspect_failed", hostName, "failed to detect architecture", stderr, err)
		return "", nil
	}

	arch, err := architecture.Normalize(stdout)
	if err != nil {
		report.AddBlocker(architecture.CodeUnsupported, hostName, err.Error())
		return "", nil
	}
	return arch, nil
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
		report.AddWarning("host.ntp.inspect_failed", hostName, inspectionFindingMessage("failed to inspect time synchronization status; falling back to node clock skew check", stderr, err))
	} else if strings.TrimSpace(stdout) != "yes" {
		report.AddWarning("host.ntp.unsynchronized", hostName, "time synchronization is not confirmed by timedatectl; falling back to node clock skew check")
	}
	return nil
}

func (v *HostValidator) checkClockSkew(hostConnections []hostConnection, report *Report) error {
	clockFacts := make([]hostClockFact, 0, len(hostConnections))
	for _, hostConn := range hostConnections {
		stdout, stderr, err := hostConn.conn.RunCommand(hostEpochCommand)
		if err != nil {
			addHostInspectionBlocker(report, "host.clock.inspect_failed", hostConn.host, "failed to inspect system clock", stderr, err)
			continue
		}

		epoch, err := strconv.ParseInt(strings.TrimSpace(stdout), 10, 64)
		if err != nil {
			report.AddBlocker("host.clock.unparseable", hostConn.host, fmt.Sprintf("system clock value could not be parsed: %s", strings.TrimSpace(stdout)))
			continue
		}

		clockFacts = append(clockFacts, hostClockFact{host: hostConn.host, epoch: epoch})
	}

	if len(clockFacts) < 2 {
		return nil
	}

	minFact := clockFacts[0]
	maxFact := clockFacts[0]
	for _, fact := range clockFacts[1:] {
		if fact.epoch < minFact.epoch {
			minFact = fact
		}
		if fact.epoch > maxFact.epoch {
			maxFact = fact
		}
	}

	skew := maxFact.epoch - minFact.epoch
	if skew > maxAllowedClockSkewSeconds {
		report.AddBlocker(
			"host.clock.skew",
			"prepare",
			fmt.Sprintf(
				"System clock skew across nodes is %d seconds, exceeding the allowed %d seconds; earliest: [%s], latest: [%s]",
				skew,
				maxAllowedClockSkewSeconds,
				minFact.host,
				maxFact.host,
			),
		)
		v.addClockSyncGuidance(report)
	}
	return nil
}

// addClockSyncGuidance only prints instructions; changing clocks requires the
// operator to first verify the suggested reference node's time.
func (v *HostValidator) addClockSyncGuidance(report *Report) {
	reference := v.cluster.GetFirstServer()
	if reference == nil {
		return
	}
	address := reference.InternalAddress
	if address == "" {
		address = reference.Address
	}
	user := reference.User
	if user == "" {
		user = "root"
	}
	portOption := ""
	if reference.Port != 0 && reference.Port != 22 {
		portOption = fmt.Sprintf("-p %d ", reference.Port)
	}
	destination := "'" + strings.ReplaceAll(user+"@"+address, "'", "'\"'\"'") + "'"
	command := fmt.Sprintf(`SERVER_EPOCH=$(ssh %s%s date +%%s) && sudo timedatectl set-ntp false && sudo date -s "@${SERVER_EPOCH}" && sudo hwclock --systohc --utc`, portOption, destination)
	for _, host := range v.cluster.Hosts {
		if host.Name == reference.Name {
			continue
		}
		report.AddInfo("host.clock.sync_hint", host.Name, fmt.Sprintf(
			"First confirm reference node %s has the correct time; example (run on %s, requires SSH access to the reference): %s ; this disables automatic time synchronization; restore it after configuring a reachable NTP source, then retry installation",
			reference.Name, host.Name, command,
		))
	}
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

	report.AddBlocker(code, hostName, inspectionFindingMessage(message, stderr, err))
}

func inspectionFindingMessage(message, stderr string, err error) string {
	detail := err.Error()
	if trimmed := strings.TrimSpace(stderr); trimmed != "" {
		detail = fmt.Sprintf("%s: %s", detail, trimmed)
	}

	return fmt.Sprintf("%s: %s", message, detail)
}

func kubernetesServiceStatusCommand(serviceName string) string {
	return fmt.Sprintf("systemctl is-active %s 2>/dev/null || echo inactive", serviceName)
}
