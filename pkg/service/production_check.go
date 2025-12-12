package service

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/check/production"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// ProductionCheckServiceImpl implements production environment checks
type ProductionCheckServiceImpl struct {
	clusterScope *scope.ClusterScope
}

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
	fmt.Println("  - Running production environment checks...")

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
	logger := &productionCheckAdapterLogger{}
	checker := production.NewProductionChecker(
		s.clusterScope.Cluster,
		executors,
		logger,
		nil, // progress interface (not implemented yet)
		production.DefaultProductionThresholds(),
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
			fmt.Println("\n    ⚠️  Production checks failed but continuing due to --skip-production-check")
			fmt.Println(errorSummary)
		} else {
			fmt.Println("\n    ✗ Production checks FAILED - environment does not meet requirements")
			fmt.Println(errorSummary)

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
			fmt.Println("\n    ⚠️  Continuing installation despite failed checks...")
		}
	} else {
		fmt.Println("\n    ✓ All production checks passed")
	}

	return nil
}

// displayReport displays the production check report
func (s *ProductionCheckServiceImpl) displayReport(report *production.ProductionCheckReport) {
	fmt.Println("\n    === Production Check Results ===")

	// Hardware results
	fmt.Println("\n    Hardware Checks:")
	for nodeName, result := range report.HardwareResults {
		status := "✓"
		if !result.Pass {
			status = "✗"
		}
		fmt.Printf("      %s %s: %d cores, %dGB RAM, %dGB disk\n",
			status, nodeName, result.CPUCores, result.MemoryGB, result.DiskSpaceGB)

		// Show warnings
		for _, warning := range result.Warnings {
			fmt.Printf("        ⚠️  %s\n", warning)
		}

		// Show errors
		for _, errMsg := range result.Errors {
			fmt.Printf("        ✗ %s\n", errMsg)
		}
	}

	// Disk IO results
	if len(report.DiskIOResults) > 0 {
		fmt.Println("\n    Disk I/O Checks:")
		for key, result := range report.DiskIOResults {
			status := "✓"
			if !result.Pass {
				status = "✗"
			}
			fmt.Printf("      %s %s: Read %.0f MB/s, Write %.0f MB/s, %d/%d IOPS\n",
				status, key, result.ReadMBps, result.WriteMBps, result.ReadIOPS, result.WriteIOPS)
			if result.Message != "" {
				fmt.Printf("        %s\n", result.Message)
			}
		}
	}

	// Network results
	if len(report.NetworkResults) > 0 {
		fmt.Println("\n    Network Checks:")
		for _, result := range report.NetworkResults {
			status := "✓"
			if !result.Pass {
				status = "✗"
			}
			fmt.Printf("      %s %s → %s: %.2fms latency, %.0f Mbps, %.2f%% loss\n",
				status, result.SourceNode, result.TargetNode,
				result.Latency, result.Bandwidth, result.PacketLoss)
			if result.Message != "" {
				fmt.Printf("        %s\n", result.Message)
			}
		}
	}

	fmt.Printf("\n    Duration: %v\n", report.Duration)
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
	fmt.Printf("    [Check] "+format+"\n", v...)
}

func (l *productionCheckAdapterLogger) Warn(format string, v ...interface{}) {
	fmt.Printf("    [Check WARN] "+format+"\n", v...)
}

func (l *productionCheckAdapterLogger) Error(format string, v ...interface{}) {
	fmt.Printf("    [Check ERROR] "+format+"\n", v...)
}
