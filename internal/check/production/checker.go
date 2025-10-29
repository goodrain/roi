package production

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
)

// ProductionCheckerImpl implements ProductionChecker interface
type ProductionCheckerImpl struct {
	cluster    *v1alpha1.Cluster
	logger     Logger
	progress   StepProgress
	thresholds *CheckThresholds
	executors  map[string]SSHExecutor // key: node name
}

// NewProductionChecker creates a new production checker
func NewProductionChecker(
	cluster *v1alpha1.Cluster,
	executors map[string]SSHExecutor,
	logger Logger,
	progress StepProgress,
	thresholds *CheckThresholds,
) ProductionChecker {
	if thresholds == nil {
		thresholds = DefaultProductionThresholds()
	}

	return &ProductionCheckerImpl{
		cluster:    cluster,
		logger:     logger,
		progress:   progress,
		thresholds: thresholds,
		executors:  executors,
	}
}

// RunChecks performs all production environment checks
func (p *ProductionCheckerImpl) RunChecks() (*ProductionCheckReport, error) {
	report := &ProductionCheckReport{
		StartTime:       time.Now(),
		HardwareResults: make(map[string]*HardwareResult),
		DiskIOResults:   make(map[string]*DiskIOResult),
		NetworkResults:  make([]NetworkResult, 0),
	}

	p.logger.Info("Starting production environment checks...")

	// 1. Hardware checks (all nodes)
	if err := p.runHardwareChecks(report); err != nil {
		return nil, fmt.Errorf("hardware checks failed: %w", err)
	}

	// 2. Disk IO checks (nodes with LVM config)
	if err := p.runDiskIOChecks(report); err != nil {
		return nil, fmt.Errorf("disk IO checks failed: %w", err)
	}

	// 3. Network checks (multi-node clusters only)
	if !p.cluster.IsSingleNodeMode() {
		if err := p.runNetworkChecks(report); err != nil {
			return nil, fmt.Errorf("network checks failed: %w", err)
		}
	}

	report.EndTime = time.Now()
	report.Duration = report.EndTime.Sub(report.StartTime)

	// 4. Evaluate overall result
	report.OverallPass = p.evaluateReport(report)
	report.Summary = p.generateSummary(report)

	p.logger.Info("Production checks completed in %v", report.Duration)

	return report, nil
}

func (p *ProductionCheckerImpl) runHardwareChecks(report *ProductionCheckReport) error {
	if p.progress != nil {
		p.progress.UpdateSubStep("Checking hardware resources on all nodes")
	}

	for _, host := range p.cluster.Hosts {
		if p.progress != nil {
			p.progress.StartNodeProcessing(host.Address)
		}

		executor, ok := p.executors[host.Name]
		if !ok {
			return fmt.Errorf("no executor for node %s", host.Name)
		}

		nodeInfo := &NodeInfo{
			Name:            host.Name,
			Address:         host.Address,
			InternalAddress: host.InternalAddress,
			User:            host.User,
		}

		checker := NewHardwareChecker(nodeInfo, executor, p.logger, p.thresholds)
		result, err := checker.Check()
		if err != nil {
			return fmt.Errorf("hardware check failed for node %s: %w", host.Name, err)
		}

		report.HardwareResults[host.Name] = result

		if p.progress != nil {
			p.progress.CompleteNodeStep(host.Address)
		}

		if !result.Pass {
			p.logger.Warn("Node %s failed hardware checks", host.Name)
		}
	}

	return nil
}

func (p *ProductionCheckerImpl) runDiskIOChecks(report *ProductionCheckReport) error {
	if !p.cluster.Storage.LVM.Enabled {
		p.logger.Info("LVM not enabled, skipping disk IO checks")
		return nil
	}

	// Check if devices are specified
	if len(p.cluster.Storage.LVM.Devices) == 0 {
		p.logger.Info("LVM using auto-scan mode, skipping pre-deployment disk IO checks")
		p.logger.Info("Disk IO will be validated during LVM auto-configuration")
		return nil
	}

	if p.progress != nil {
		p.progress.UpdateSubStep("Checking disk IO performance")
	}

	// Test specified devices on all hosts
	for _, host := range p.cluster.Hosts {
		if p.progress != nil {
			p.progress.StartNodeProcessing(host.Address)
		}

		executor, ok := p.executors[host.Name]
		if !ok {
			return fmt.Errorf("no executor for node %s", host.Name)
		}

		nodeInfo := &NodeInfo{
			Name:            host.Name,
			Address:         host.Address,
			InternalAddress: host.InternalAddress,
			User:            host.User,
		}

		// Test each specified device
		for _, device := range p.cluster.Storage.LVM.Devices {
			p.logger.Info("Testing disk IO for %s on node %s", device, host.Name)

			checker := NewDiskIOChecker(nodeInfo, executor, p.logger, p.thresholds)
			result, err := checker.Check(device)
			if err != nil {
				return fmt.Errorf("disk IO check failed for %s on node %s: %w", device, host.Name, err)
			}

			key := fmt.Sprintf("%s:%s", host.Name, device)
			report.DiskIOResults[key] = result

			if !result.Pass {
				p.logger.Warn("Disk %s on node %s failed IO checks: %s", device, host.Name, result.Message)
			}
		}

		if p.progress != nil {
			p.progress.CompleteNodeStep(host.Address)
		}
	}

	return nil
}

func (p *ProductionCheckerImpl) runNetworkChecks(report *ProductionCheckReport) error {
	if p.progress != nil {
		p.progress.UpdateSubStep("Checking network quality between nodes")
	}

	// Prepare node info list
	nodes := make([]*NodeInfo, 0, len(p.cluster.Hosts))
	for _, host := range p.cluster.Hosts {
		nodes = append(nodes, &NodeInfo{
			Name:            host.Name,
			Address:         host.Address,
			InternalAddress: host.InternalAddress,
			User:            host.User,
		})
	}

	// Create network checker
	networkChecker := NewNetworkChecker(p.logger, p.thresholds)

	// Register executors
	if nc, ok := networkChecker.(*NetworkCheckerImpl); ok {
		for nodeName, executor := range p.executors {
			nc.RegisterExecutor(nodeName, executor)
		}
	}

	// Start iperf3 servers on all nodes (best effort)
	for nodeName, executor := range p.executors {
		if err := StartIperf3Server(executor, p.logger); err != nil {
			p.logger.Warn("Failed to start iperf3 server on node %s: %v", nodeName, err)
		}
	}

	// Check all node pairs
	results, err := networkChecker.CheckClusterNetwork(nodes)
	if err != nil {
		return fmt.Errorf("network checks failed: %w", err)
	}

	report.NetworkResults = results

	// Stop iperf3 servers
	for nodeName, executor := range p.executors {
		if err := StopIperf3Server(executor, p.logger); err != nil {
			p.logger.Debug("Failed to stop iperf3 server on node %s: %v", nodeName, err)
		}
	}

	return nil
}

func (p *ProductionCheckerImpl) evaluateReport(report *ProductionCheckReport) bool {
	// Hardware checks: any node with errors fails the overall check
	for nodeName, result := range report.HardwareResults {
		if !result.Pass {
			p.logger.Error("Node %s failed hardware checks", nodeName)
			return false
		}
	}

	// Disk IO checks: any disk with poor performance fails the overall check
	for key, result := range report.DiskIOResults {
		if !result.Pass {
			p.logger.Error("Disk %s failed IO checks: %s", key, result.Message)
			return false
		}
	}

	// Network checks: any node pair with poor network fails the overall check
	for _, result := range report.NetworkResults {
		if !result.Pass {
			p.logger.Error("Network check failed (%s -> %s): %s",
				result.SourceNode, result.TargetNode, result.Message)
			return false
		}
	}

	return true
}

func (p *ProductionCheckerImpl) generateSummary(report *ProductionCheckReport) string {
	var sb strings.Builder

	sb.WriteString("=== Production Environment Check Report ===\n\n")
	sb.WriteString(fmt.Sprintf("Check Time: %s\n", report.StartTime.Format("2006-01-02 15:04:05")))
	sb.WriteString(fmt.Sprintf("Duration: %v\n\n", report.Duration))

	// Hardware summary
	sb.WriteString("Hardware Checks:\n")
	for nodeName, result := range report.HardwareResults {
		status := "✓ PASS"
		if !result.Pass {
			status = "✗ FAIL"
		}
		sb.WriteString(fmt.Sprintf("  [%s] %s - CPU:%d cores, Memory:%dGB, Disk:%dGB, OS:%s\n",
			status, nodeName, result.CPUCores, result.MemoryGB, result.DiskSpaceGB, result.OSVersion))

		for _, err := range result.Errors {
			sb.WriteString(fmt.Sprintf("    ✗ Error: %s\n", err))
		}
		for _, warn := range result.Warnings {
			sb.WriteString(fmt.Sprintf("    ⚠ Warning: %s\n", warn))
		}
	}

	// Disk IO summary
	if len(report.DiskIOResults) > 0 {
		sb.WriteString("\nDisk IO Performance:\n")
		for key, result := range report.DiskIOResults {
			status := "✓ PASS"
			if !result.Pass {
				status = "✗ FAIL"
			}
			sb.WriteString(fmt.Sprintf("  [%s] %s - Read:%.0fMB/s, Write:%.0fMB/s, ReadIOPS:%d, WriteIOPS:%d, Latency:%.2fms\n",
				status, key, result.ReadMBps, result.WriteMBps, result.ReadIOPS, result.WriteIOPS, result.Latency))

			if !result.Pass {
				sb.WriteString(fmt.Sprintf("    ✗ %s\n", result.Message))
			}
		}
	}

	// Network summary
	if len(report.NetworkResults) > 0 {
		sb.WriteString("\nNetwork Quality:\n")
		for _, result := range report.NetworkResults {
			status := "✓ PASS"
			if !result.Pass {
				status = "✗ FAIL"
			}

			if result.Bandwidth > 0 {
				sb.WriteString(fmt.Sprintf("  [%s] %s -> %s - Latency:%.2fms, Bandwidth:%.0fMbps, Loss:%.2f%%\n",
					status, result.SourceNode, result.TargetNode, result.Latency, result.Bandwidth, result.PacketLoss))
			} else {
				sb.WriteString(fmt.Sprintf("  [%s] %s -> %s - Latency:%.2fms, Loss:%.2f%%\n",
					status, result.SourceNode, result.TargetNode, result.Latency, result.PacketLoss))
			}

			if !result.Pass {
				sb.WriteString(fmt.Sprintf("    ✗ %s\n", result.Message))
			}
		}
	}

	// Overall conclusion
	sb.WriteString("\n" + strings.Repeat("=", 50) + "\n")
	if report.OverallPass {
		sb.WriteString("Overall Result: ✓ PASS - Ready for production deployment\n")
	} else {
		sb.WriteString("Overall Result: ✗ FAIL - Please fix the issues above before deployment\n")
	}

	return sb.String()
}

// SaveReport saves the report to files (JSON + TXT)
func (p *ProductionCheckerImpl) SaveReport(report *ProductionCheckReport, dirPath string) error {
	// Create directory if not exists
	if err := os.MkdirAll(dirPath, 0755); err != nil {
		return fmt.Errorf("failed to create report directory: %w", err)
	}

	timestamp := report.StartTime.Format("20060102-150405")

	// Save JSON report
	jsonPath := filepath.Join(dirPath, fmt.Sprintf("production-check-%s.json", timestamp))
	jsonData, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal report to JSON: %w", err)
	}

	if err := os.WriteFile(jsonPath, jsonData, 0644); err != nil {
		return fmt.Errorf("failed to write JSON report: %w", err)
	}

	p.logger.Info("JSON report saved: %s", jsonPath)

	// Save text report
	txtPath := filepath.Join(dirPath, fmt.Sprintf("production-check-%s.txt", timestamp))
	if err := os.WriteFile(txtPath, []byte(report.Summary), 0644); err != nil {
		return fmt.Errorf("failed to write text report: %w", err)
	}

	p.logger.Info("Text report saved: %s", txtPath)

	return nil
}
