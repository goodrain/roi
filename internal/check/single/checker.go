package single

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// BasicCheckerImpl implements BasicChecker interface for single-node checks
type BasicCheckerImpl struct {
	nodeName string
	executor SSHExecutor
	logger   Logger
}

// NewBasicChecker creates a new basic checker for single-node installation
func NewBasicChecker(nodeName string, executor SSHExecutor, logger Logger) BasicChecker {
	return &BasicCheckerImpl{
		nodeName: nodeName,
		executor: executor,
		logger:   logger,
	}
}

// Check performs all basic checks required for single-node installation
func (c *BasicCheckerImpl) Check() (*BasicCheckResult, error) {
	result := &BasicCheckResult{
		NodeName: c.nodeName,
		Warnings: make([]string, 0),
		Errors:   make([]string, 0),
	}

	c.logger.Info("Running basic environment checks for single-node installation...")

	// 1. Check Architecture
	if err := c.checkArchitecture(result); err != nil {
		return nil, fmt.Errorf("architecture check failed: %w", err)
	}

	// 2. Check CPU
	if err := c.checkCPU(result); err != nil {
		return nil, fmt.Errorf("CPU check failed: %w", err)
	}

	// 3. Check Memory
	if err := c.checkMemory(result); err != nil {
		return nil, fmt.Errorf("memory check failed: %w", err)
	}

	// 4. Check Disk Space
	if err := c.checkDiskSpace(result); err != nil {
		return nil, fmt.Errorf("disk space check failed: %w", err)
	}

	// 5. Check OS
	if err := c.checkOS(result); err != nil {
		return nil, fmt.Errorf("OS check failed: %w", err)
	}

	// 6. Check Kernel
	if err := c.checkKernel(result); err != nil {
		return nil, fmt.Errorf("kernel check failed: %w", err)
	}

	// 7. Check DNS Configuration
	if err := c.checkDNSConfig(result); err != nil {
		return nil, fmt.Errorf("DNS configuration check failed: %w", err)
	}

	// Evaluate overall result
	result.Pass = len(result.Errors) == 0

	return result, nil
}

func (c *BasicCheckerImpl) checkArchitecture(result *BasicCheckResult) error {
	output, err := c.executor.ExecuteCommand("uname -m")
	if err != nil {
		return err
	}

	arch := strings.TrimSpace(output)
	normalized := normalizeArch(arch)
	if normalized == "" {
		result.Errors = append(result.Errors,
			fmt.Sprintf("Unsupported architecture: %s (only x86_64/amd64 and aarch64/arm64 are supported)", arch))
		return nil
	}

	result.Architecture = normalized
	c.logger.Info("Architecture: %s (%s)", normalized, arch)

	return nil
}

func (c *BasicCheckerImpl) checkCPU(result *BasicCheckResult) error {
	output, err := c.executor.ExecuteCommand("nproc")
	if err != nil {
		return err
	}

	cores, err := strconv.Atoi(strings.TrimSpace(output))
	if err != nil {
		return fmt.Errorf("failed to parse CPU cores: %w", err)
	}
	result.CPUCores = cores

	// Single-node minimum: 2 cores (development), recommended: 4 cores
	if cores < 2 {
		result.Errors = append(result.Errors,
			fmt.Sprintf("Insufficient CPU cores: %d (minimum required: 2)", cores))
	} else if cores < 4 {
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("CPU cores below recommended: %d (recommended: 4 for better performance)", cores))
	}

	c.logger.Info("CPU: %d cores", cores)
	return nil
}

func (c *BasicCheckerImpl) checkMemory(result *BasicCheckResult) error {
	output, err := c.executor.ExecuteCommand("free -g | grep Mem | awk '{print $2}'")
	if err != nil {
		return err
	}

	memoryGB, err := strconv.Atoi(strings.TrimSpace(output))
	if err != nil {
		return fmt.Errorf("failed to parse memory: %w", err)
	}
	result.MemoryGB = memoryGB

	// Single-node minimum: 4GB (development), recommended: 8GB
	if memoryGB < 4 {
		result.Errors = append(result.Errors,
			fmt.Sprintf("Insufficient memory: %dGB (minimum required: 4GB)", memoryGB))
	} else if memoryGB < 8 {
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("Memory below recommended: %dGB (recommended: 8GB for better performance)", memoryGB))
	}

	c.logger.Info("Memory: %dGB", memoryGB)
	return nil
}

func (c *BasicCheckerImpl) checkDiskSpace(result *BasicCheckResult) error {
	output, err := c.executor.ExecuteCommand("df -BG / | tail -1 | awk '{print $2}' | sed 's/G//'")
	if err != nil {
		return err
	}

	diskGB, err := strconv.Atoi(strings.TrimSpace(output))
	if err != nil {
		return fmt.Errorf("failed to parse disk space: %w", err)
	}
	result.DiskSpaceGB = diskGB

	// Single-node minimum: 50GB, recommended: 100GB
	if diskGB < 50 {
		result.Errors = append(result.Errors,
			fmt.Sprintf("Insufficient disk space: %dGB (minimum required: 50GB)", diskGB))
	} else if diskGB < 100 {
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("Disk space below recommended: %dGB (recommended: 100GB)", diskGB))
	}

	c.logger.Info("Disk space: %dGB", diskGB)
	return nil
}

func (c *BasicCheckerImpl) checkOS(result *BasicCheckResult) error {
	output, err := c.executor.ExecuteCommand("lsb_release -ds 2>/dev/null || cat /etc/os-release | grep PRETTY_NAME | cut -d '\"' -f2")
	if err != nil {
		return err
	}

	result.OSVersion = strings.TrimSpace(output)

	// Check if OS is supported
	supportedOS := []string{"Ubuntu", "CentOS", "Red Hat", "Rocky", "AlmaLinux", "Anolis", "Alibaba Cloud Linux", "Alinux", "SUSE", "openSUSE", "Debian", "openEuler"}
	supported := false
	for _, os := range supportedOS {
		if strings.Contains(result.OSVersion, os) {
			supported = true
			break
		}
	}

	if !supported {
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("Unsupported OS detected: %s (supported: Ubuntu, CentOS, RHEL, Rocky, Anolis, Alinux, SUSE, Debian, openEuler)", result.OSVersion))
	}

	c.logger.Info("OS: %s", result.OSVersion)
	return nil
}

func (c *BasicCheckerImpl) checkKernel(result *BasicCheckResult) error {
	output, err := c.executor.ExecuteCommand("uname -r")
	if err != nil {
		return err
	}

	result.KernelVersion = strings.TrimSpace(output)

	// Check kernel version (minimum 4.x for Kubernetes)
	if !c.checkKernelCompatibility(result.KernelVersion) {
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("Kernel version may be too old: %s (recommended: 4.x or higher)", result.KernelVersion))
	}

	c.logger.Info("Kernel: %s", result.KernelVersion)
	return nil
}

func (c *BasicCheckerImpl) checkKernelCompatibility(kernel string) bool {
	// Parse kernel version and check if >= 4.0
	re := regexp.MustCompile(`^(\d+)\.`)
	matches := re.FindStringSubmatch(kernel)
	if len(matches) >= 2 {
		majorVersion, err := strconv.Atoi(matches[1])
		if err == nil {
			return majorVersion >= 4
		}
	}
	return false
}

func (c *BasicCheckerImpl) checkDNSConfig(result *BasicCheckResult) error {
	// Check if /etc/resolv.conf exists and is not empty
	output, err := c.executor.ExecuteCommand("test -f /etc/resolv.conf && cat /etc/resolv.conf")
	if err != nil {
		result.DNSConfigured = false
		result.Errors = append(result.Errors,
			"DNS configuration file /etc/resolv.conf not found or not accessible")
		c.logger.Error("/etc/resolv.conf not accessible")
		return nil
	}

	content := strings.TrimSpace(output)

	// Check if file is empty
	if content == "" {
		result.DNSConfigured = false
		result.Errors = append(result.Errors,
			"DNS configuration file /etc/resolv.conf is empty - CoreDNS will fail to start. Please configure at least one nameserver")
		c.logger.Error("/etc/resolv.conf is empty")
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
		c.logger.Error("No nameserver in /etc/resolv.conf")
		return nil
	}

	// DNS is properly configured
	result.DNSConfigured = true
	result.DNSServers = strings.Join(nameservers, ", ")
	c.logger.Info("DNS: %s", result.DNSServers)

	return nil
}

// normalizeArch normalizes architecture names to standard format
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
