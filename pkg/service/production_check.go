package service

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/check/production"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// ProductionCheckServiceImpl implements production environment checks
type ProductionCheckServiceImpl struct {
	clusterScope *scope.ClusterScope
}

var newProductionCheckerStep = production.NewProductionChecker

// NewProductionCheckService creates a new production check service
func NewProductionCheckService(clusterScope *scope.ClusterScope) Service {
	return &ProductionCheckServiceImpl{
		clusterScope: clusterScope,
	}
}

// Name returns the service name
func (s *ProductionCheckServiceImpl) Name() string {
	return "ProductionCheckService"
}

// PreCheck performs pre-check validation
func (s *ProductionCheckServiceImpl) PreCheck() error {
	// Ensure all hosts are accessible
	for _, host := range s.clusterScope.Cluster.Hosts {
		conn, err := s.clusterScope.SSHManager.Connect(&host)
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", host.Name, err)
		}
		if !conn.IsAlive() {
			return fmt.Errorf("connection to %s is not alive", host.Name)
		}
	}
	return nil
}

// Install runs production environment checks
func (s *ProductionCheckServiceImpl) Install() error {
	return s.RunProductionChecks()
}

// PostCheck is not needed for production checks
func (s *ProductionCheckServiceImpl) PostCheck() error {
	return nil
}

// RunProductionChecks performs comprehensive production environment checks
func (s *ProductionCheckServiceImpl) RunProductionChecks() error {
	logger.Log.Info("message: [production] Running production environment checks")

	// Create SSH executors for all hosts
	executors := make(map[string]production.SSHExecutor)
	for _, host := range s.clusterScope.Cluster.Hosts {
		conn, err := s.clusterScope.SSHManager.Connect(&host)
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", host.Name, err)
		}

		// Create adapter for SSHExecutor interface
		executors[host.Name] = &sshExecutorAdapter{
			conn:     conn,
			hostName: host.Name,
		}
	}

	// Create production checker with adapter logger
	logAdapter := &productionCheckAdapterLogger{}
	multiArch := s.clusterScope.Options != nil && s.clusterScope.Options.MultiArch
	checker := newProductionCheckerStep(
		s.clusterScope.Cluster,
		executors,
		logAdapter,
		nil, // progress interface (not implemented yet)
		production.DefaultProductionThresholds(),
		multiArch,
	)

	// Run checks
	report, err := checker.RunChecks()
	if err != nil {
		return fmt.Errorf("production checks failed: %w", err)
	}

	// Display results
	s.displayReport(report)

	// Check if all checks passed
	if !report.OverallPass {
		// Build specific error message
		errorSummary := s.buildErrorSummary(report)
		if s.clusterScope.Options.SkipProductionCheck {
			logger.Log.Warn("warning: [production] Production checks failed but continuing due to --skip-production-check")
			logger.Log.Warn(errorSummary)
		} else {
			logger.Log.Error("failed: [production] Production checks failed - environment does not meet requirements")
			logger.Log.Error(errorSummary)

			// Check if any node has disk space issues - this is a critical error that cannot be bypassed
			hasDiskSpaceError := false
			for _, result := range report.HardwareResults {
				for _, err := range result.Errors {
					if strings.Contains(err, "Insufficient disk space") {
						hasDiskSpaceError = true
						break
					}
				}
				if hasDiskSpaceError {
					break
				}
			}

			if hasDiskSpaceError {
				logger.Log.Error("❌ Installation cannot continue: One or more nodes have insufficient disk space")
				logger.Log.Error("   Please free up disk space or use systems with adequate storage")
				return fmt.Errorf("installation cancelled: insufficient disk space on one or more nodes")
			}

			// Ask user for confirmation for other errors
			if err := s.confirmContinue(); err != nil {
				return err
			}
			logger.Log.Warn("warning: [production] Continuing installation despite failed checks")
		}
	} else {
		logger.Log.Info("success: [production] All production checks passed")
	}

	return nil
}

// displayReport displays the production check report
func (s *ProductionCheckServiceImpl) displayReport(report *production.ProductionCheckReport) {
	for _, line := range renderProductionReportLines(report) {
		switch line.level {
		case "warning":
			logger.Log.Warn(line.text)
		case "error":
			logger.Log.Error(line.text)
		default:
			logger.Log.Info(line.text)
		}
	}
}

// buildErrorSummary builds a concise summary of what failed
func (s *ProductionCheckServiceImpl) buildErrorSummary(report *production.ProductionCheckReport) string {
	var summary []string
	summary = append(summary, "\n    Failed checks summary:")

	// Count failures by type
	hardwareFailures := 0
	diskIOFailures := 0
	networkFailures := 0

	for _, result := range report.HardwareResults {
		if !result.Pass {
			hardwareFailures++
		}
	}

	for _, result := range report.DiskIOResults {
		if !result.Pass {
			diskIOFailures++
		}
	}

	for _, result := range report.NetworkResults {
		if !result.Pass {
			networkFailures++
		}
	}

	// Show concise summary
	if hardwareFailures > 0 {
		summary = append(summary, fmt.Sprintf("    • %d node(s) failed hardware requirements", hardwareFailures))
		// Show most common issues
		memoryIssues := 0
		diskIssues := 0
		cpuIssues := 0
		for _, result := range report.HardwareResults {
			if !result.Pass {
				for _, err := range result.Errors {
					if strings.Contains(err, "memory") {
						memoryIssues++
					}
					if strings.Contains(err, "disk") {
						diskIssues++
					}
					if strings.Contains(err, "CPU") {
						cpuIssues++
					}
				}
			}
		}
		if memoryIssues > 0 {
			summary = append(summary, fmt.Sprintf("      - Insufficient memory on %d node(s)", memoryIssues))
		}
		if diskIssues > 0 {
			summary = append(summary, fmt.Sprintf("      - Insufficient disk space on %d node(s)", diskIssues))
		}
		if cpuIssues > 0 {
			summary = append(summary, fmt.Sprintf("      - Insufficient CPU on %d node(s)", cpuIssues))
		}
	}

	if diskIOFailures > 0 {
		summary = append(summary, fmt.Sprintf("    • %d disk(s) failed I/O performance test", diskIOFailures))
	}

	if networkFailures > 0 {
		summary = append(summary, fmt.Sprintf("    • %d network path(s) failed quality test", networkFailures))
	}

	return strings.Join(summary, "\n")
}

// confirmContinue asks user for confirmation to continue with installation
func (s *ProductionCheckServiceImpl) confirmContinue() error {
	fmt.Println()
	fmt.Println("    ⚠️  Environment does not meet production requirements.")
	fmt.Println("    Continuing may result in:")
	fmt.Println("      • Poor system performance")
	fmt.Println("      • Installation failures")
	fmt.Println("      • Unstable operations")
	fmt.Println()
	fmt.Print("    Do you want to continue anyway? [y/N]: ")

	var response string
	fmt.Scanln(&response)

	response = strings.ToLower(strings.TrimSpace(response))

	if response != "y" && response != "yes" {
		fmt.Println()
		fmt.Println("    Installation cancelled by user")
		fmt.Println("    Tip: Use --skip-production-check to bypass this check")
		return fmt.Errorf("installation cancelled: production environment requirements not met")
	}

	return nil
}

// sshExecutorAdapter adapts scope.SSHConnection to production.SSHExecutor interface
type sshExecutorAdapter struct {
	conn     scope.SSHConnection
	hostName string
}

func (a *sshExecutorAdapter) ExecuteCommand(cmd string) (string, error) {
	stdout, stderr, err := a.conn.RunCommand(cmd)
	if err != nil {
		return "", fmt.Errorf("command failed (stderr: %s): %w", stderr, err)
	}
	return stdout, nil
}

func (a *sshExecutorAdapter) CopyFile(localPath, remotePath string) error {
	// Not implemented yet - production checks don't need file copy for now
	return fmt.Errorf("CopyFile not implemented")
}

func (a *sshExecutorAdapter) CopyFileFrom(remotePath, localPath string) error {
	// Not implemented yet - production checks don't need file copy for now
	return fmt.Errorf("CopyFileFrom not implemented")
}

// productionCheckAdapterLogger adapts production check Logger interface to fmt.Println
type productionCheckAdapterLogger struct{}

func (l *productionCheckAdapterLogger) Debug(format string, v ...interface{}) {
	// Skip debug logs for cleaner output
}

func (l *productionCheckAdapterLogger) Info(format string, v ...interface{}) {
	logger.Log.Info(fmt.Sprintf("message: [production] "+format, v...))
}

func (l *productionCheckAdapterLogger) Warn(format string, v ...interface{}) {
	logger.Log.Warn(fmt.Sprintf("warning: [production] "+format, v...))
}

func (l *productionCheckAdapterLogger) Error(format string, v ...interface{}) {
	logger.Log.Error(fmt.Sprintf("error: [production] "+format, v...))
}
