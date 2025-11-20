package production

import (
	"encoding/json"
	"fmt"
	"strconv"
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
func (d *DiskIOCheckerImpl) Check(target string) (*DiskIOResult, error) {
	startTime := time.Now()
	d.logger.Info("Node %s: starting disk IO check for %s", d.node.Name, target)

	// Check if fio is available
	_, err := d.executor.ExecuteCommand("which fio")
	useFio := (err == nil)

	if !useFio {
		d.logger.Warn("Node %s: fio not available, using dd for basic disk IO test", d.node.Name)
		// Try to install fio (best effort, don't fail if installation fails)
		if err := d.ensureFioInstalled(); err == nil {
			useFio = true
			d.logger.Info("Node %s: fio installed successfully", d.node.Name)
		}
	}

	if useFio {
		// Use fio for comprehensive testing
		return d.checkWithFio(target, startTime)
	} else {
		// Use dd for basic testing (works in offline environments)
		return d.checkWithDD(target, startTime)
	}
}

// checkWithFio performs comprehensive disk IO checks using fio
func (d *DiskIOCheckerImpl) checkWithFio(device string, startTime time.Time) (*DiskIOResult, error) {
	result := &DiskIOResult{
		NodeName: d.node.Name,
		Device:   device,
	}

	// 1. Check if device exists and is writable
	if err := d.validateDevice(device); err != nil {
		return nil, fmt.Errorf("device validation failed: %w", err)
	}

	// 2. Run sequential read test
	readSpeed, err := d.testSequentialRead(device)
	if err != nil {
		return nil, fmt.Errorf("sequential read test failed: %w", err)
	}
	result.ReadMBps = readSpeed

	// 3. Run sequential write test
	writeSpeed, err := d.testSequentialWrite(device)
	if err != nil {
		return nil, fmt.Errorf("sequential write test failed: %w", err)
	}
	result.WriteMBps = writeSpeed

	// 4. Run random read IOPS test
	readIOPS, err := d.testRandomReadIOPS(device)
	if err != nil {
		return nil, fmt.Errorf("random read IOPS test failed: %w", err)
	}
	result.ReadIOPS = readIOPS

	// 5. Run random write IOPS test
	writeIOPS, err := d.testRandomWriteIOPS(device)
	if err != nil {
		return nil, fmt.Errorf("random write IOPS test failed: %w", err)
	}
	result.WriteIOPS = writeIOPS

	// 6. Run latency test
	latency, err := d.testLatency(device)
	if err != nil {
		return nil, fmt.Errorf("latency test failed: %w", err)
	}
	result.Latency = latency

	result.TestDuration = time.Since(startTime)

	// 7. Evaluate results
	result.Pass, result.Message = d.evaluateResult(result)

	d.logger.Info("Node %s: disk IO check completed in %v", d.node.Name, result.TestDuration)

	return result, nil
}

// checkWithDD performs basic disk IO checks using dd (works offline)
func (d *DiskIOCheckerImpl) checkWithDD(target string, startTime time.Time) (*DiskIOResult, error) {
	result := &DiskIOResult{
		NodeName: d.node.Name,
		Device:   target,
	}

	// Determine test file path
	testFile := ""
	if target == "/" {
		testFile = "/tmp/diskio_test"
	} else {
		// For block devices, test on a temporary mount or use direct write
		testFile = target
	}

	d.logger.Info("Node %s: using dd for disk IO test (file: %s)", d.node.Name, testFile)

	// Test sequential write speed using dd
	writeSpeed, err := d.testWriteWithDD(testFile)
	if err != nil {
		return nil, fmt.Errorf("dd write test failed: %w", err)
	}
	result.WriteMBps = writeSpeed

	// Test sequential read speed using dd
	readSpeed, err := d.testReadWithDD(testFile)
	if err != nil {
		d.logger.Warn("Node %s: dd read test failed: %v", d.node.Name, err)
		readSpeed = 0 // Non-fatal, continue
	}
	result.ReadMBps = readSpeed

	// Cleanup test file
	if target == "/" {
		d.executor.ExecuteCommand(fmt.Sprintf("rm -f %s 2>/dev/null", testFile))
	}

	// Set approximate IOPS and latency (dd doesn't measure these)
	result.ReadIOPS = 0
	result.WriteIOPS = 0
	result.Latency = 0

	result.TestDuration = time.Since(startTime)

	// Evaluate results (relaxed thresholds for dd)
	result.Pass, result.Message = d.evaluateResultDD(result)

	d.logger.Info("Node %s: dd disk IO check completed in %v", d.node.Name, result.TestDuration)

	return result, nil
}

// testWriteWithDD tests write speed using dd
func (d *DiskIOCheckerImpl) testWriteWithDD(testFile string) (float64, error) {
	// Write 1GB with 1MB blocks using dd
	// dd if=/dev/zero of=testfile bs=1M count=1024 oflag=direct 2>&1
	cmd := fmt.Sprintf("dd if=/dev/zero of=%s bs=1M count=1024 oflag=direct 2>&1 | grep -oP '\\d+(\\.\\d+)? MB/s' | head -1", testFile)
	output, err := d.executor.ExecuteCommand(cmd)
	if err != nil {
		return 0, err
	}

	// Parse output like "123.4 MB/s"
	output = strings.TrimSpace(output)
	speedStr := strings.TrimSuffix(output, " MB/s")
	speed, err := strconv.ParseFloat(speedStr, 64)
	if err != nil {
		return 0, fmt.Errorf("failed to parse dd output: %s", output)
	}

	return speed, nil
}

// testReadWithDD tests read speed using dd
func (d *DiskIOCheckerImpl) testReadWithDD(testFile string) (float64, error) {
	// Read the test file using dd
	// dd if=testfile of=/dev/null bs=1M 2>&1
	cmd := fmt.Sprintf("dd if=%s of=/dev/null bs=1M 2>&1 | grep -oP '\\d+(\\.\\d+)? MB/s' | head -1", testFile)
	output, err := d.executor.ExecuteCommand(cmd)
	if err != nil {
		return 0, err
	}

	// Parse output
	output = strings.TrimSpace(output)
	speedStr := strings.TrimSuffix(output, " MB/s")
	speed, err := strconv.ParseFloat(speedStr, 64)
	if err != nil {
		return 0, fmt.Errorf("failed to parse dd output: %s", output)
	}

	return speed, nil
}

// evaluateResultDD evaluates dd test results with relaxed thresholds
func (d *DiskIOCheckerImpl) evaluateResultDD(result *DiskIOResult) (bool, string) {
	var issues []string

	// Relaxed thresholds for dd (only sequential read/write)
	minWriteSpeed := d.thresholds.MinWriteMBps * 0.5 // 50% of fio threshold
	minReadSpeed := d.thresholds.MinReadMBps * 0.5

	// Check write speed
	if result.WriteMBps > 0 && result.WriteMBps < minWriteSpeed {
		issues = append(issues, fmt.Sprintf("Write speed too slow: %.2f MB/s (minimum: %.2f MB/s)",
			result.WriteMBps, minWriteSpeed))
	}

	// Check read speed (if measured)
	if result.ReadMBps > 0 && result.ReadMBps < minReadSpeed {
		issues = append(issues, fmt.Sprintf("Read speed too slow: %.2f MB/s (minimum: %.2f MB/s)",
			result.ReadMBps, minReadSpeed))
	}

	if len(issues) > 0 {
		return false, strings.Join(issues, "; ") + " (tested with dd, fio unavailable)"
	}

	return true, fmt.Sprintf("Basic disk IO test passed: Write=%.0fMB/s, Read=%.0fMB/s (tested with dd)",
		result.WriteMBps, result.ReadMBps)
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
