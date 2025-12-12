package service

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/check/single"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// SingleNodeCheckServiceImpl implements basic checks for single-node installation
type SingleNodeCheckServiceImpl struct {
	clusterScope *scope.ClusterScope
}

// NewSingleNodeCheckService creates a new single-node check service
func NewSingleNodeCheckService(clusterScope *scope.ClusterScope) Service {
	return &SingleNodeCheckServiceImpl{
		clusterScope: clusterScope,
	}
}

// Name returns the service name
func (s *SingleNodeCheckServiceImpl) Name() string {
	return "SingleNodeCheckService"
}

// PreCheck performs pre-check validation
func (s *SingleNodeCheckServiceImpl) PreCheck() error {
	// Ensure the host is accessible
	if len(s.clusterScope.Cluster.Hosts) == 0 {
		return fmt.Errorf("no hosts configured")
	}

	host := &s.clusterScope.Cluster.Hosts[0]
	conn, err := s.clusterScope.SSHManager.Connect(host)
	if err != nil {
		return fmt.Errorf("failed to connect to %s: %w", host.Name, err)
	}
	if !conn.IsAlive() {
		return fmt.Errorf("connection to %s is not alive", host.Name)
	}

	return nil
}

// Install runs basic environment checks for single-node installation
func (s *SingleNodeCheckServiceImpl) Install() error {
	return s.RunBasicChecks()
}

// PostCheck is not needed for checks
func (s *SingleNodeCheckServiceImpl) PostCheck() error {
	return nil
}

// RunBasicChecks performs basic environment checks
func (s *SingleNodeCheckServiceImpl) RunBasicChecks() error {
	if len(s.clusterScope.Cluster.Hosts) == 0 {
		return fmt.Errorf("no hosts configured")
	}

	// Single-node installation: check the first (and only) host
	host := &s.clusterScope.Cluster.Hosts[0]

	logger.Log.Info("=" + strings.Repeat("=", 60))
	logger.Log.Info("   Basic Environment Checks - Single Node Installation")
	logger.Log.Info("=" + strings.Repeat("=", 60))
	logger.Log.Info("")
	logger.Log.Infof("Node: %s (%s)", host.Name, host.Address)
	logger.Log.Info("")

	// Connect to host
	conn, err := s.clusterScope.SSHManager.Connect(host)
	if err != nil {
		return fmt.Errorf("failed to connect to %s: %w", host.Name, err)
	}

	// Create SSH executor adapter
	executor := &singleCheckExecutorAdapter{conn: conn}

	// Create logger adapter
	loggerAdapter := &singleCheckLoggerAdapter{}

	// Create checker
	checker := single.NewBasicChecker(host.Name, executor, loggerAdapter)

	// Run checks
	result, err := checker.Check()
	if err != nil {
		return fmt.Errorf("basic checks failed: %w", err)
	}

	// Display results
	s.displayResults(result)

	// Check if there are any errors or warnings
	if !result.Pass {
		logger.Log.Error("")
		logger.Log.Error("=" + strings.Repeat("=", 60))
		logger.Log.Error("   Basic checks FAILED - Please fix the errors above")
		logger.Log.Error("=" + strings.Repeat("=", 60))

		// Check if disk space is insufficient - this is a critical error that cannot be bypassed
		hasDiskSpaceError := false
		for _, err := range result.Errors {
			if strings.Contains(err, "Insufficient disk space") {
				hasDiskSpaceError = true
				break
			}
		}

		if hasDiskSpaceError {
			logger.Log.Error("")
			logger.Log.Error("❌ Installation cannot continue: Insufficient disk space")
			logger.Log.Error("   Please free up disk space or use a system with adequate storage")
			return fmt.Errorf("installation cancelled: insufficient disk space")
		}

		// Ask user for confirmation to continue for other errors
		if err := s.confirmContinue(result); err != nil {
			return err
		}

		logger.Log.Warn("")
		logger.Log.Warn("⚠️  Continuing installation despite failed checks...")
		logger.Log.Warn("")
	} else if len(result.Warnings) > 0 {
		// Passed but has warnings - ask for confirmation
		logger.Log.Info("")

		// Ask user for confirmation to continue
		if err := s.confirmContinueWithWarnings(result); err != nil {
			return err
		}

		logger.Log.Info("")
		logger.Log.Info("⚠️  Continuing installation with warnings...")
		logger.Log.Info("")
	} else {
		// All checks passed without warnings
		logger.Log.Info("")
		logger.Log.Info("=" + strings.Repeat("=", 60))
		logger.Log.Info("   ✓ All basic checks PASSED")
		logger.Log.Info("=" + strings.Repeat("=", 60))
		logger.Log.Info("")
	}

	return nil
}

func (s *SingleNodeCheckServiceImpl) displayResults(result *single.BasicCheckResult) {
	logger.Log.Info("-" + strings.Repeat("-", 60))
	logger.Log.Info("  Check Results Summary")
	logger.Log.Info("-" + strings.Repeat("-", 60))
	logger.Log.Info("")

	// Architecture
	if result.Architecture != "" {
		logger.Log.Info(fmt.Sprintf("✓ Architecture:   %s", result.Architecture))
	}

	// CPU
	if result.CPUCores > 0 {
		logger.Log.Info(fmt.Sprintf("✓ CPU:            %d cores", result.CPUCores))
	}

	// Memory
	if result.MemoryGB > 0 {
		logger.Log.Info(fmt.Sprintf("✓ Memory:         %d GB", result.MemoryGB))
	}

	// Disk
	if result.DiskSpaceGB > 0 {
		logger.Log.Info(fmt.Sprintf("✓ Disk Space:     %d GB", result.DiskSpaceGB))
	}

	// OS
	if result.OSVersion != "" {
		logger.Log.Info(fmt.Sprintf("✓ OS:             %s", result.OSVersion))
	}

	// Kernel
	if result.KernelVersion != "" {
		logger.Log.Info(fmt.Sprintf("✓ Kernel:         %s", result.KernelVersion))
	}

	// DNS
	if result.DNSConfigured {
		logger.Log.Info(fmt.Sprintf("✓ DNS:            %s", result.DNSServers))
	} else {
		logger.Log.Error("✗ DNS:            Not configured")
	}

	// Warnings
	if len(result.Warnings) > 0 {
		logger.Log.Info("")
		logger.Log.Warn("Warnings:")
		for i, warn := range result.Warnings {
			logger.Log.Warn(fmt.Sprintf("  %d. %s", i+1, warn))
		}
	}

	// Errors
	if len(result.Errors) > 0 {
		logger.Log.Info("")
		logger.Log.Error("Errors:")
		for i, err := range result.Errors {
			logger.Log.Error(fmt.Sprintf("  %d. %s", i+1, err))
		}
	}
}

// singleCheckExecutorAdapter adapts scope.SSHConnection to single.SSHExecutor interface
type singleCheckExecutorAdapter struct {
	conn scope.SSHConnection
}

func (e *singleCheckExecutorAdapter) ExecuteCommand(cmd string) (string, error) {
	stdout, _, err := e.conn.RunCommand(cmd)
	return stdout, err
}

// singleCheckLoggerAdapter adapts to single.Logger interface
type singleCheckLoggerAdapter struct{}

func (l *singleCheckLoggerAdapter) Debug(format string, v ...interface{}) {
	if len(v) > 0 {
		logger.Log.Debugf(format, v...)
	} else {
		logger.Log.Debug(format)
	}
}

func (l *singleCheckLoggerAdapter) Info(format string, v ...interface{}) {
	if len(v) > 0 {
		logger.Log.Infof(format, v...)
	} else {
		logger.Log.Info(format)
	}
}

func (l *singleCheckLoggerAdapter) Warn(format string, v ...interface{}) {
	if len(v) > 0 {
		logger.Log.Warnf(format, v...)
	} else {
		logger.Log.Warn(format)
	}
}

func (l *singleCheckLoggerAdapter) Error(format string, v ...interface{}) {
	if len(v) > 0 {
		logger.Log.Errorf(format, v...)
	} else {
		logger.Log.Error(format)
	}
}

// confirmContinue asks user for confirmation to continue with installation
func (s *SingleNodeCheckServiceImpl) confirmContinue(result *single.BasicCheckResult) error {
	logger.Log.Info("")
	logger.Log.Warn("⚠️  Environment does not meet minimum requirements.")
	logger.Log.Warn("Continuing may result in:")
	logger.Log.Warn("  • Installation failures")
	logger.Log.Warn("  • Poor system performance")
	logger.Log.Warn("  • Unstable operations")
	logger.Log.Info("")

	// Show specific issues
	if len(result.Errors) > 0 {
		logger.Log.Warn("Critical issues:")
		for _, err := range result.Errors {
			logger.Log.Warnf("  • %s", err)
		}
		logger.Log.Info("")
	}

	fmt.Print("Do you want to continue anyway? [y/N]: ")

	var response string
	fmt.Scanln(&response)

	response = strings.ToLower(strings.TrimSpace(response))

	if response != "y" && response != "yes" {
		logger.Log.Info("")
		logger.Log.Info("Installation cancelled by user")
		return fmt.Errorf("installation cancelled: environment requirements not met")
	}

	return nil
}

// confirmContinueWithWarnings asks user for confirmation when there are warnings
func (s *SingleNodeCheckServiceImpl) confirmContinueWithWarnings(result *single.BasicCheckResult) error {
	logger.Log.Warn("⚠️  Environment has warnings that may affect performance or stability.")
	logger.Log.Info("")

	fmt.Print("Continue with installation? [y/N]: ")

	var response string
	fmt.Scanln(&response)

	response = strings.ToLower(strings.TrimSpace(response))

	if response != "y" && response != "yes" {
		logger.Log.Info("")
		logger.Log.Info("Installation cancelled by user")
		return fmt.Errorf("installation cancelled: user chose not to continue with warnings")
	}

	return nil
}
