package production

import (
	"fmt"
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
	// TODO: Re-enable disk IO checks after reimplementation
	// if err := p.runDiskIOChecks(report); err != nil {
	// 	return nil, fmt.Errorf("disk IO checks failed: %w", err)
	// }

	// 3. Network checks (multi-node clusters only)
	// TODO: Re-enable network checks after reimplementation
	// if !p.cluster.IsSingleNodeMode() {
	// 	if err := p.runNetworkChecks(report); err != nil {
	// 		return nil, fmt.Errorf("network checks failed: %w", err)
	// 	}
	// }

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

		// Log check result immediately with details
		if !result.Pass {
			p.logger.Error("Node %s hardware check FAILED:", host.Name)
			for _, err := range result.Errors {
				p.logger.Error("  ✗ %s", err)
			}
			for _, warn := range result.Warnings {
				p.logger.Warn("  ⚠ %s", warn)
			}
		} else {
			p.logger.Info("Node %s hardware check PASSED: %d cores, %dGB RAM, %dGB disk",
				host.Name, result.CPUCores, result.MemoryGB, result.DiskSpaceGB)
		}
	}

	// Check architecture consistency across cluster
	if err := p.checkArchitectureConsistency(report); err != nil {
		return fmt.Errorf("architecture consistency check failed: %w", err)
	}

	return nil
}

// checkArchitectureConsistency verifies all nodes have the same architecture
func (p *ProductionCheckerImpl) checkArchitectureConsistency(report *ProductionCheckReport) error {
	if len(report.HardwareResults) <= 1 {
		// Single node cluster, no consistency check needed
		for _, result := range report.HardwareResults {
			report.ClusterArchitecture = result.Architecture
			report.ArchConsistent = true
		}
		p.logger.Info("Single-node cluster architecture: %s", report.ClusterArchitecture)
		return nil
	}

	var clusterArch string
	archMap := make(map[string][]string) // arch -> node names

	for nodeName, result := range report.HardwareResults {
		if result.Architecture == "" {
			continue
		}

		archMap[result.Architecture] = append(archMap[result.Architecture], nodeName)

		if clusterArch == "" {
			clusterArch = result.Architecture
		}
	}

	// Check if there are multiple architectures
	if len(archMap) > 1 {
		report.ArchConsistent = false
		errMsg := "Detected different architectures in the cluster (mixed architecture not supported):\n"
		for arch, nodes := range archMap {
			errMsg += fmt.Sprintf("  %s: %v\n", arch, nodes)
		}
		p.logger.Error(errMsg)
		return fmt.Errorf("cluster architecture inconsistent: all nodes must use the same architecture (amd64 or arm64)")
	}

	// All nodes have consistent architecture
	report.ClusterArchitecture = clusterArch
	report.ArchConsistent = true
	p.logger.Info("✓ Cluster architecture consistency check passed: %s", clusterArch)

	return nil
}

func (p *ProductionCheckerImpl) runDiskIOChecks(report *ProductionCheckReport) error {
	if p.progress != nil {
		p.progress.UpdateSubStep("Checking disk IO performance")
	}

	// Determine what to test
	var devicesToTest map[string][]string // map[nodeName][]devices

	if p.cluster.Storage.LVM.Enabled && len(p.cluster.Storage.LVM.NodeDevices) > 0 {
		// LVM enabled with specified nodeDevices - test those devices
		devicesToTest = make(map[string][]string)
		for _, host := range p.cluster.Hosts {
			if devices, ok := p.cluster.Storage.LVM.NodeDevices[host.Name]; ok && len(devices) > 0 {
				devicesToTest[host.Name] = devices
				p.logger.Info("Testing LVM devices for %s: %v", host.Name, devices)
			} else {
				// No devices specified for this node - test root partition
				devicesToTest[host.Name] = []string{"/"}
			}
		}
	} else {
		// No LVM or auto-scan mode - test root partition
		devicesToTest = make(map[string][]string)
		for _, host := range p.cluster.Hosts {
			// Use root partition (/) for testing
			devicesToTest[host.Name] = []string{"/"}
		}
		p.logger.Info("Testing root partition (/) on all nodes")
	}

	// Test disk IO on all hosts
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

		// Test each device/partition
		devices := devicesToTest[host.Name]
		for _, target := range devices {
			p.logger.Info("Testing disk IO for %s on node %s", target, host.Name)

			checker := NewDiskIOChecker(nodeInfo, executor, p.logger, p.thresholds)
			result, err := checker.Check(target)
			if err != nil {
				p.logger.Warn("Disk IO check failed for %s on node %s: %v (skipping)", target, host.Name, err)
				// Don't fail the entire check, just warn and skip
				continue
			}

			key := fmt.Sprintf("%s:%s", host.Name, target)
			report.DiskIOResults[key] = result

			if !result.Pass {
				p.logger.Warn("Disk %s on node %s failed IO checks: %s", target, host.Name, result.Message)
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
	sb.WriteString(fmt.Sprintf("Duration: %v\n", report.Duration))

	// Architecture info
	if report.ClusterArchitecture != "" {
		archStatus := "✓"
		if !report.ArchConsistent {
			archStatus = "✗"
		}
		sb.WriteString(fmt.Sprintf("Cluster Architecture: [%s] %s\n\n", archStatus, report.ClusterArchitecture))
	}

	// Hardware summary
	sb.WriteString("Hardware Checks:\n")
	for nodeName, result := range report.HardwareResults {
		status := "✓ PASS"
		if !result.Pass {
			status = "✗ FAIL"
		}
		sb.WriteString(fmt.Sprintf("  [%s] %s - Arch:%s, CPU:%d cores, Memory:%dGB, Disk:%dGB, OS:%s\n",
			status, nodeName, result.Architecture, result.CPUCores, result.MemoryGB, result.DiskSpaceGB, result.OSVersion))

		// Show DNS configuration
		if result.DNSConfigured {
			sb.WriteString(fmt.Sprintf("    ✓ DNS: %s\n", result.DNSServers))
		} else {
			sb.WriteString("    ✗ DNS: Not configured\n")
		}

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
