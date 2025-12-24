package production

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// HardwareCheckerImpl implements HardwareChecker interface
type HardwareCheckerImpl struct {
	node       *NodeInfo
	executor   SSHExecutor
	logger     Logger
	thresholds *CheckThresholds
}

// NewHardwareChecker creates a new hardware checker
func NewHardwareChecker(node *NodeInfo, executor SSHExecutor, logger Logger, thresholds *CheckThresholds) HardwareChecker {
	return &HardwareCheckerImpl{
		node:       node,
		executor:   executor,
		logger:     logger,
		thresholds: thresholds,
	}
}

// Check performs comprehensive hardware checks
func (h *HardwareCheckerImpl) Check() (*HardwareResult, error) {
	result := &HardwareResult{
		NodeName: h.node.Name,
		Warnings: make([]string, 0),
		Errors:   make([]string, 0),
	}

	// 1. Check Architecture
	if err := h.checkArchitecture(result); err != nil {
		return nil, fmt.Errorf("architecture check failed: %w", err)
	}

	// 2. Check CPU
	if err := h.checkCPU(result); err != nil {
		return nil, fmt.Errorf("CPU check failed: %w", err)
	}

	// 3. Check Memory
	if err := h.checkMemory(result); err != nil {
		return nil, fmt.Errorf("memory check failed: %w", err)
	}

	// 4. Check Disk Space
	if err := h.checkDiskSpace(result); err != nil {
		return nil, fmt.Errorf("disk space check failed: %w", err)
	}

	// 5. Check OS Version
	if err := h.checkOS(result); err != nil {
		return nil, fmt.Errorf("OS check failed: %w", err)
	}

	// 6. Check Kernel Version
	if err := h.checkKernel(result); err != nil {
		return nil, fmt.Errorf("kernel check failed: %w", err)
	}

	// 7. Check Systemd
	if err := h.checkSystemd(result); err != nil {
		h.logger.Warn("Node %s: systemd check failed: %v", h.node.Name, err)
		result.Warnings = append(result.Warnings, fmt.Sprintf("Systemd check failed: %v", err))
	}

	// 8. Check SELinux
	if err := h.checkSELinux(result); err != nil {
		h.logger.Debug("Node %s: SELinux check failed: %v", h.node.Name, err)
	}

	// 9. Check Firewall
	if err := h.checkFirewall(result); err != nil {
		h.logger.Debug("Node %s: firewall check failed: %v", h.node.Name, err)
	}

	// 10. Check Time Sync
	if err := h.checkTimeSync(result); err != nil {
		h.logger.Debug("Node %s: time sync check failed: %v", h.node.Name, err)
	}

	// 11. Check DNS Configuration
	if err := h.checkDNSConfig(result); err != nil {
		return nil, fmt.Errorf("DNS configuration check failed: %w", err)
	}

	// Evaluate overall result
	result.Pass = len(result.Errors) == 0

	return result, nil
}

func (h *HardwareCheckerImpl) checkCPU(result *HardwareResult) error {
	// Get CPU cores
	output, err := h.executor.ExecuteCommand("nproc")
	if err != nil {
		return err
	}

	cores, err := strconv.Atoi(strings.TrimSpace(output))
	if err != nil {
		return fmt.Errorf("failed to parse CPU cores: %w", err)
	}
	result.CPUCores = cores

	// Get CPU model
	output, err = h.executor.ExecuteCommand("lscpu | grep 'Model name' | cut -d ':' -f2 | xargs")
	if err == nil {
		result.CPUModel = strings.TrimSpace(output)
	}

	// Validate CPU cores
	if cores < h.thresholds.MinCPUCores {
		result.Errors = append(result.Errors,
			fmt.Sprintf("Insufficient CPU cores: %d (minimum required: %d)", cores, h.thresholds.MinCPUCores))
	} else if cores < h.thresholds.MinCPUCores*2 {
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("CPU cores below recommended: %d (recommended: %d)", cores, h.thresholds.MinCPUCores*2))
	}

	return nil
}

func (h *HardwareCheckerImpl) checkMemory(result *HardwareResult) error {
	// Get memory in GB
	output, err := h.executor.ExecuteCommand("free -g | grep Mem | awk '{print $2}'")
	if err != nil {
		return err
	}

	memoryGB, err := strconv.Atoi(strings.TrimSpace(output))
	if err != nil {
		return fmt.Errorf("failed to parse memory: %w", err)
	}
	result.MemoryGB = memoryGB

	// Validate memory
	if memoryGB < h.thresholds.MinMemoryGB {
		result.Errors = append(result.Errors,
			fmt.Sprintf("Insufficient memory: %dGB (minimum required: %dGB)", memoryGB, h.thresholds.MinMemoryGB))
	} else if memoryGB < h.thresholds.MinMemoryGB*2 {
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("Memory below recommended: %dGB (recommended: %dGB)", memoryGB, h.thresholds.MinMemoryGB*2))
	}

	return nil
}

func (h *HardwareCheckerImpl) checkDiskSpace(result *HardwareResult) error {
	// Get root partition space in GB
	output, err := h.executor.ExecuteCommand("df -BG / | tail -1 | awk '{print $2}' | sed 's/G//'")
	if err != nil {
		return err
	}

	diskGB, err := strconv.Atoi(strings.TrimSpace(output))
	if err != nil {
		return fmt.Errorf("failed to parse disk space: %w", err)
	}
	result.DiskSpaceGB = diskGB

	// Validate disk space
	if diskGB < h.thresholds.MinDiskGB {
		result.Errors = append(result.Errors,
			fmt.Sprintf("Insufficient disk space: %dGB (minimum required: %dGB)", diskGB, h.thresholds.MinDiskGB))
	}

	return nil
}

func (h *HardwareCheckerImpl) checkOS(result *HardwareResult) error {
	// Try lsb_release first
	output, err := h.executor.ExecuteCommand("lsb_release -ds 2>/dev/null || cat /etc/os-release | grep PRETTY_NAME | cut -d '\"' -f2")
	if err != nil {
		return err
	}

	result.OSVersion = strings.TrimSpace(output)

	// Check if OS is supported
	supportedOS := []string{"Ubuntu", "CentOS", "Red Hat", "Rocky", "AlmaLinux", "Anolis", "Alibaba Cloud Linux", "Alinux"}
	supported := false
	for _, os := range supportedOS {
		if strings.Contains(result.OSVersion, os) {
			supported = true
			break
		}
	}

	if !supported {
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("Unsupported OS: %s (supported: Ubuntu, CentOS/RHEL/Rocky/AlmaLinux/Anolis/Alinux series)", result.OSVersion))
	}

	return nil
}

func (h *HardwareCheckerImpl) checkKernel(result *HardwareResult) error {
	output, err := h.executor.ExecuteCommand("uname -r")
	if err != nil {
		return err
	}

	result.KernelVersion = strings.TrimSpace(output)

	// Extract kernel version (e.g., "4.18.0" from "4.18.0-348.el8.x86_64")
	re := regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)`)
	matches := re.FindStringSubmatch(result.KernelVersion)
	if len(matches) >= 4 {
		major, _ := strconv.Atoi(matches[1])
		minor, _ := strconv.Atoi(matches[2])

		// Check minimum kernel version (4.18 for RHEL 8, 4.15 for Ubuntu 18.04)
		if major < 4 || (major == 4 && minor < 15) {
			result.Errors = append(result.Errors,
				fmt.Sprintf("Kernel version too old: %s (minimum required: 4.15)", result.KernelVersion))
		}
	}

	return nil
}

func (h *HardwareCheckerImpl) checkSystemd(result *HardwareResult) error {
	output, err := h.executor.ExecuteCommand("systemctl --version | head -1 | awk '{print $2}'")
	if err != nil {
		return err
	}

	result.SystemdVersion = strings.TrimSpace(output)
	return nil
}

func (h *HardwareCheckerImpl) checkSELinux(result *HardwareResult) error {
	output, err := h.executor.ExecuteCommand("getenforce 2>/dev/null || echo 'Not installed'")
	if err != nil {
		result.SELinuxStatus = "Unknown"
		return nil
	}

	status := strings.TrimSpace(output)
	result.SELinuxStatus = status

	if status == "Enforcing" {
		result.Warnings = append(result.Warnings,
			"SELinux is in Enforcing mode, may cause installation issues (recommend: Permissive or Disabled)")
	}

	return nil
}

func (h *HardwareCheckerImpl) checkFirewall(result *HardwareResult) error {
	// Check firewalld
	output, err := h.executor.ExecuteCommand("systemctl is-active firewalld 2>/dev/null || echo 'inactive'")
	if err == nil {
		status := strings.TrimSpace(output)
		result.FirewallStatus = status

		if status == "active" {
			result.Warnings = append(result.Warnings,
				"Firewalld is active, ensure required ports are open")
		}
		return nil
	}

	// Check ufw (Ubuntu)
	output, err = h.executor.ExecuteCommand("ufw status 2>/dev/null | head -1")
	if err == nil && strings.Contains(output, "active") {
		result.FirewallStatus = "active (ufw)"
		result.Warnings = append(result.Warnings,
			"UFW firewall is active, ensure required ports are open")
		return nil
	}

	result.FirewallStatus = "inactive"
	return nil
}

func (h *HardwareCheckerImpl) checkTimeSync(result *HardwareResult) error {
	// Check if time is synchronized via timedatectl
	// Try multiple formats as output varies across systemd versions and locales

	// First try: "System clock synchronized" (older systemd versions)
	output, err := h.executor.ExecuteCommand("timedatectl status 2>/dev/null | grep 'System clock synchronized' | awk '{print $4}'")
	synced := strings.TrimSpace(output)

	// Second try: "NTP synchronized" (newer systemd versions)
	if synced == "" || err != nil {
		output, err = h.executor.ExecuteCommand("timedatectl status 2>/dev/null | grep 'NTP synchronized' | awk '{print $3}'")
		if err != nil {
			result.TimeSync = false
			result.Warnings = append(result.Warnings, "Unable to verify time synchronization")
			return nil
		}
		synced = strings.TrimSpace(output)
	}

	result.TimeSync = (synced == "yes")

	if !result.TimeSync {
		result.Errors = append(result.Errors,
			"System time not synchronized, may cause certificate validation failures")
	}

	return nil
}

func (h *HardwareCheckerImpl) checkArchitecture(result *HardwareResult) error {
	// Get system architecture
	output, err := h.executor.ExecuteCommand("uname -m")
	if err != nil {
		return err
	}

	arch := strings.TrimSpace(output)

	// Normalize architecture name
	normalized := normalizeArch(arch)
	if normalized == "" {
		result.Errors = append(result.Errors,
			fmt.Sprintf("Unsupported architecture: %s (only x86_64/amd64 and aarch64/arm64 are supported)", arch))
		return nil
	}

	result.Architecture = normalized
	h.logger.Info("Node %s: Architecture %s (%s)", h.node.Name, normalized, arch)

	return nil
}

// normalizeArch normalizes architecture names to standard format
// x86_64, amd64 -> amd64
// aarch64, arm64 -> arm64
func normalizeArch(arch string) string {
	switch arch {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	default:
		return ""
	}
}

func (h *HardwareCheckerImpl) checkDNSConfig(result *HardwareResult) error {
	// Check if /etc/resolv.conf exists and is not empty
	output, err := h.executor.ExecuteCommand("test -f /etc/resolv.conf && cat /etc/resolv.conf")
	if err != nil {
		result.DNSConfigured = false
		result.Errors = append(result.Errors,
			"DNS configuration file /etc/resolv.conf not found or not accessible")
		h.logger.Error("Node %s: /etc/resolv.conf not accessible", h.node.Name)
		return nil
	}

	content := strings.TrimSpace(output)

	// Check if file is empty
	if content == "" {
		result.DNSConfigured = false
		result.Errors = append(result.Errors,
			"DNS configuration file /etc/resolv.conf is empty - CoreDNS will fail to start. Please configure at least one nameserver")
		h.logger.Error("Node %s: /etc/resolv.conf is empty", h.node.Name)
		return nil
	}

	// Extract nameserver entries
	nameservers := []string{}
	lines := strings.Split(content, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		// Skip empty lines and comments
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Check for nameserver directive
		if strings.HasPrefix(line, "nameserver") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				nameservers = append(nameservers, fields[1])
			}
		}
	}

	// Verify at least one nameserver is configured
	if len(nameservers) == 0 {
		result.DNSConfigured = false
		result.Errors = append(result.Errors,
			"No nameserver found in /etc/resolv.conf - CoreDNS will fail to start. Please add at least one 'nameserver' entry")
		h.logger.Error("Node %s: no nameserver in /etc/resolv.conf", h.node.Name)
		return nil
	}

	// DNS is properly configured
	result.DNSConfigured = true
	result.DNSServers = strings.Join(nameservers, ", ")
	h.logger.Info("Node %s: DNS configured with nameservers: %s", h.node.Name, result.DNSServers)

	return nil
}
