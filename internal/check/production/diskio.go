package production

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// DiskIOCheckerImpl implements DiskIOChecker interface
type DiskIOCheckerImpl struct {
	node       *NodeInfo
	executor   SSHExecutor
	logger     Logger
	thresholds *CheckThresholds
}

// NewDiskIOChecker creates a new disk IO checker
func NewDiskIOChecker(node *NodeInfo, executor SSHExecutor, logger Logger, thresholds *CheckThresholds) DiskIOChecker {
	return &DiskIOCheckerImpl{
		node:       node,
		executor:   executor,
		logger:     logger,
		thresholds: thresholds,
	}
}

// FioResult represents fio test output
type FioResult struct {
	Jobs []struct {
		Read struct {
			BWBytes int64 `json:"bw_bytes"`
			IOPS    float64 `json:"iops"`
		} `json:"read"`
		Write struct {
			BWBytes int64 `json:"bw_bytes"`
			IOPS    float64 `json:"iops"`
		} `json:"write"`
		LatNS struct {
			Mean float64 `json:"mean"`
		} `json:"lat_ns"`
	} `json:"jobs"`
}

// Check performs comprehensive disk IO checks
func (d *DiskIOCheckerImpl) Check(device string) (*DiskIOResult, error) {
	result := &DiskIOResult{
		NodeName: d.node.Name,
		Device:   device,
	}

	startTime := time.Now()
	d.logger.Info("Node %s: starting disk IO check for device %s", d.node.Name, device)

	// 1. Install fio if not present
	if err := d.ensureFioInstalled(); err != nil {
		return nil, fmt.Errorf("failed to install fio: %w", err)
	}

	// 2. Check if device exists and is writable
	if err := d.validateDevice(device); err != nil {
		return nil, fmt.Errorf("device validation failed: %w", err)
	}

	// 3. Run sequential read test
	readSpeed, err := d.testSequentialRead(device)
	if err != nil {
		return nil, fmt.Errorf("sequential read test failed: %w", err)
	}
	result.ReadMBps = readSpeed

	// 4. Run sequential write test
	writeSpeed, err := d.testSequentialWrite(device)
	if err != nil {
		return nil, fmt.Errorf("sequential write test failed: %w", err)
	}
	result.WriteMBps = writeSpeed

	// 5. Run random read IOPS test
	readIOPS, err := d.testRandomReadIOPS(device)
	if err != nil {
		return nil, fmt.Errorf("random read IOPS test failed: %w", err)
	}
	result.ReadIOPS = readIOPS

	// 6. Run random write IOPS test
	writeIOPS, err := d.testRandomWriteIOPS(device)
	if err != nil {
		return nil, fmt.Errorf("random write IOPS test failed: %w", err)
	}
	result.WriteIOPS = writeIOPS

	// 7. Run latency test
	latency, err := d.testLatency(device)
	if err != nil {
		return nil, fmt.Errorf("latency test failed: %w", err)
	}
	result.Latency = latency

	result.TestDuration = time.Since(startTime)

	// 8. Evaluate results
	result.Pass, result.Message = d.evaluateResult(result)

	d.logger.Info("Node %s: disk IO check completed in %v", d.node.Name, result.TestDuration)

	return result, nil
}

func (d *DiskIOCheckerImpl) ensureFioInstalled() error {
	// Check if fio is installed
	_, err := d.executor.ExecuteCommand("which fio")
	if err == nil {
		return nil // Already installed
	}

	d.logger.Info("Node %s: installing fio", d.node.Name)

	// Try to install fio
	installCmds := []string{
		"yum install -y fio 2>/dev/null",           // RHEL/CentOS
		"dnf install -y fio 2>/dev/null",           // Fedora/RHEL 8+
		"apt-get update && apt-get install -y fio 2>/dev/null", // Ubuntu/Debian
	}

	for _, cmd := range installCmds {
		_, err := d.executor.ExecuteCommand(cmd)
		if err == nil {
			// Verify installation
			_, verifyErr := d.executor.ExecuteCommand("which fio")
			if verifyErr == nil {
				d.logger.Info("Node %s: fio installed successfully", d.node.Name)
				return nil
			}
		}
	}

	return fmt.Errorf("failed to install fio on node %s", d.node.Name)
}

func (d *DiskIOCheckerImpl) validateDevice(device string) error {
	// Check if device exists
	cmd := fmt.Sprintf("test -e %s && echo 'exists' || echo 'not found'", device)
	output, err := d.executor.ExecuteCommand(cmd)
	if err != nil {
		return err
	}

	if strings.TrimSpace(output) != "exists" {
		return fmt.Errorf("device %s not found", device)
	}

	// Check if device is a block device
	cmd = fmt.Sprintf("test -b %s && echo 'block' || echo 'not block'", device)
	output, err = d.executor.ExecuteCommand(cmd)
	if err != nil {
		return err
	}

	if strings.TrimSpace(output) != "block" {
		return fmt.Errorf("device %s is not a block device", device)
	}

	return nil
}

func (d *DiskIOCheckerImpl) testSequentialRead(device string) (float64, error) {
	d.logger.Debug("Node %s: testing sequential read on %s", d.node.Name, device)

	// fio sequential read test: 1GB, 1MB block size, direct IO
	cmd := fmt.Sprintf(
		"fio --name=seqread --rw=read --bs=1M --size=1G --numjobs=1 --direct=1 --filename=%s --output-format=json 2>/dev/null",
		device,
	)

	output, err := d.executor.ExecuteCommand(cmd)
	if err != nil {
		return 0, err
	}

	speed, err := d.parseFioOutput(output, "read")
	if err != nil {
		return 0, err
	}

	d.logger.Debug("Node %s: sequential read speed: %.2f MB/s", d.node.Name, speed)
	return speed, nil
}

func (d *DiskIOCheckerImpl) testSequentialWrite(device string) (float64, error) {
	d.logger.Debug("Node %s: testing sequential write on %s", d.node.Name, device)

	cmd := fmt.Sprintf(
		"fio --name=seqwrite --rw=write --bs=1M --size=1G --numjobs=1 --direct=1 --filename=%s --output-format=json 2>/dev/null",
		device,
	)

	output, err := d.executor.ExecuteCommand(cmd)
	if err != nil {
		return 0, err
	}

	speed, err := d.parseFioOutput(output, "write")
	if err != nil {
		return 0, err
	}

	d.logger.Debug("Node %s: sequential write speed: %.2f MB/s", d.node.Name, speed)
	return speed, nil
}

func (d *DiskIOCheckerImpl) testRandomReadIOPS(device string) (int, error) {
	d.logger.Debug("Node %s: testing random read IOPS on %s", d.node.Name, device)

	// fio random read IOPS test: 4KB block size
	cmd := fmt.Sprintf(
		"fio --name=randread --rw=randread --bs=4k --size=1G --numjobs=1 --direct=1 --runtime=30 --time_based --filename=%s --output-format=json 2>/dev/null",
		device,
	)

	output, err := d.executor.ExecuteCommand(cmd)
	if err != nil {
		return 0, err
	}

	iops, err := d.parseFioIOPS(output, "read")
	if err != nil {
		return 0, err
	}

	d.logger.Debug("Node %s: random read IOPS: %d", d.node.Name, iops)
	return iops, nil
}

func (d *DiskIOCheckerImpl) testRandomWriteIOPS(device string) (int, error) {
	d.logger.Debug("Node %s: testing random write IOPS on %s", d.node.Name, device)

	cmd := fmt.Sprintf(
		"fio --name=randwrite --rw=randwrite --bs=4k --size=1G --numjobs=1 --direct=1 --runtime=30 --time_based --filename=%s --output-format=json 2>/dev/null",
		device,
	)

	output, err := d.executor.ExecuteCommand(cmd)
	if err != nil {
		return 0, err
	}

	iops, err := d.parseFioIOPS(output, "write")
	if err != nil {
		return 0, err
	}

	d.logger.Debug("Node %s: random write IOPS: %d", d.node.Name, iops)
	return iops, nil
}

func (d *DiskIOCheckerImpl) testLatency(device string) (float64, error) {
	d.logger.Debug("Node %s: testing latency on %s", d.node.Name, device)

	cmd := fmt.Sprintf(
		"fio --name=latency --rw=randread --bs=4k --size=100M --numjobs=1 --direct=1 --filename=%s --output-format=json 2>/dev/null",
		device,
	)

	output, err := d.executor.ExecuteCommand(cmd)
	if err != nil {
		return 0, err
	}

	latency, err := d.parseFioLatency(output)
	if err != nil {
		return 0, err
	}

	d.logger.Debug("Node %s: average latency: %.2f ms", d.node.Name, latency)
	return latency, nil
}

func (d *DiskIOCheckerImpl) parseFioOutput(output, rwType string) (float64, error) {
	var result FioResult
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		return 0, fmt.Errorf("failed to parse fio output: %w", err)
	}

	if len(result.Jobs) == 0 {
		return 0, fmt.Errorf("no jobs in fio output")
	}

	var bwBytes int64
	if rwType == "read" {
		bwBytes = result.Jobs[0].Read.BWBytes
	} else {
		bwBytes = result.Jobs[0].Write.BWBytes
	}

	// Convert bytes/s to MB/s
	mbps := float64(bwBytes) / 1024 / 1024
	return mbps, nil
}

func (d *DiskIOCheckerImpl) parseFioIOPS(output, rwType string) (int, error) {
	var result FioResult
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		return 0, fmt.Errorf("failed to parse fio output: %w", err)
	}

	if len(result.Jobs) == 0 {
		return 0, fmt.Errorf("no jobs in fio output")
	}

	var iops float64
	if rwType == "read" {
		iops = result.Jobs[0].Read.IOPS
	} else {
		iops = result.Jobs[0].Write.IOPS
	}

	return int(iops), nil
}

func (d *DiskIOCheckerImpl) parseFioLatency(output string) (float64, error) {
	var result FioResult
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		return 0, fmt.Errorf("failed to parse fio output: %w", err)
	}

	if len(result.Jobs) == 0 {
		return 0, fmt.Errorf("no jobs in fio output")
	}

	// Convert nanoseconds to milliseconds
	latencyMS := result.Jobs[0].LatNS.Mean / 1000000
	return latencyMS, nil
}

func (d *DiskIOCheckerImpl) evaluateResult(result *DiskIOResult) (bool, string) {
	var issues []string

	// Check sequential read
	if result.ReadMBps < d.thresholds.MinReadMBps {
		issues = append(issues, fmt.Sprintf("Sequential read too slow: %.2f MB/s (required: %.2f MB/s)",
			result.ReadMBps, d.thresholds.MinReadMBps))
	}

	// Check sequential write
	if result.WriteMBps < d.thresholds.MinWriteMBps {
		issues = append(issues, fmt.Sprintf("Sequential write too slow: %.2f MB/s (required: %.2f MB/s)",
			result.WriteMBps, d.thresholds.MinWriteMBps))
	}

	// Check random read IOPS
	if result.ReadIOPS < d.thresholds.MinReadIOPS {
		issues = append(issues, fmt.Sprintf("Random read IOPS too low: %d (required: %d)",
			result.ReadIOPS, d.thresholds.MinReadIOPS))
	}

	// Check random write IOPS
	if result.WriteIOPS < d.thresholds.MinWriteIOPS {
		issues = append(issues, fmt.Sprintf("Random write IOPS too low: %d (required: %d)",
			result.WriteIOPS, d.thresholds.MinWriteIOPS))
	}

	// Check latency
	if result.Latency > d.thresholds.MaxLatency {
		issues = append(issues, fmt.Sprintf("Latency too high: %.2f ms (max allowed: %.2f ms)",
			result.Latency, d.thresholds.MaxLatency))
	}

	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}

	return true, fmt.Sprintf("All disk IO tests passed: Read=%.0fMB/s, Write=%.0fMB/s, ReadIOPS=%d, WriteIOPS=%d, Latency=%.2fms",
		result.ReadMBps, result.WriteMBps, result.ReadIOPS, result.WriteIOPS, result.Latency)
}

// CleanupTestFiles removes test files created by fio
func (d *DiskIOCheckerImpl) CleanupTestFiles(device string) error {
	// fio creates test files with the same name as the device path
	// We need to clean them up to avoid disk space issues
	cmd := fmt.Sprintf("rm -f %s.*.0 2>/dev/null || true", device)
	_, err := d.executor.ExecuteCommand(cmd)
	return err
}
