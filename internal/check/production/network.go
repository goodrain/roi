package production

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// NetworkCheckerImpl implements NetworkChecker interface
type NetworkCheckerImpl struct {
	logger     Logger
	thresholds *CheckThresholds
	executors  map[string]SSHExecutor // key: node name
}

// NewNetworkChecker creates a new network checker
func NewNetworkChecker(logger Logger, thresholds *CheckThresholds) NetworkChecker {
	return &NetworkCheckerImpl{
		logger:     logger,
		thresholds: thresholds,
		executors:  make(map[string]SSHExecutor),
	}
}

// RegisterExecutor registers an SSH executor for a node
func (n *NetworkCheckerImpl) RegisterExecutor(nodeName string, executor SSHExecutor) {
	n.executors[nodeName] = executor
}

// CheckPairNetwork checks network quality between two nodes
func (n *NetworkCheckerImpl) CheckPairNetwork(source, target *NodeInfo) (*NetworkResult, error) {
	result := &NetworkResult{
		SourceNode: source.Name,
		TargetNode: target.Name,
	}

	sourceExec, ok := n.executors[source.Name]
	if !ok {
		return nil, fmt.Errorf("no executor for source node %s", source.Name)
	}

	n.logger.Info("Checking network: %s -> %s", source.Name, target.Name)

	// 1. Test latency and packet loss via ping
	latency, packetLoss, err := n.testPing(sourceExec, target.InternalAddress)
	if err != nil {
		return nil, fmt.Errorf("ping test failed: %w", err)
	}
	result.Latency = latency
	result.PacketLoss = packetLoss

	// 2. Test bandwidth via iperf3
	bandwidth, err := n.testBandwidth(sourceExec, target.InternalAddress)
	if err != nil {
		n.logger.Warn("Bandwidth test failed (node %s -> %s): %v", source.Name, target.Name, err)
		// Don't fail if bandwidth test fails, just set to 0
		bandwidth = 0
	}
	result.Bandwidth = bandwidth

	// 3. Evaluate results
	result.Pass, result.Message = n.evaluateResult(result)

	return result, nil
}

// CheckClusterNetwork checks network quality between all node pairs
func (n *NetworkCheckerImpl) CheckClusterNetwork(nodes []*NodeInfo) ([]NetworkResult, error) {
	var results []NetworkResult

	// Check all pairs (avoiding duplicates)
	for i := 0; i < len(nodes); i++ {
		for j := i + 1; j < len(nodes); j++ {
			// Check i -> j
			result, err := n.CheckPairNetwork(nodes[i], nodes[j])
			if err != nil {
				return nil, fmt.Errorf("network check failed (%s -> %s): %w",
					nodes[i].Name, nodes[j].Name, err)
			}
			results = append(results, *result)

			// Also check j -> i for asymmetric network issues
			reverseResult, err := n.CheckPairNetwork(nodes[j], nodes[i])
			if err != nil {
				return nil, fmt.Errorf("network check failed (%s -> %s): %w",
					nodes[j].Name, nodes[i].Name, err)
			}
			results = append(results, *reverseResult)
		}
	}

	return results, nil
}

func (n *NetworkCheckerImpl) testPing(executor SSHExecutor, targetIP string) (latency, packetLoss float64, err error) {
	// Send 10 pings with 0.2s interval
	cmd := fmt.Sprintf("ping -c 10 -i 0.2 %s 2>&1", targetIP)
	output, err := executor.ExecuteCommand(cmd)
	if err != nil {
		return 0, 100, fmt.Errorf("ping command failed: %w", err)
	}

	// Parse packet loss
	// Example: "10 packets transmitted, 10 received, 0% packet loss"
	lossRe := regexp.MustCompile(`(\d+)% packet loss`)
	lossMatches := lossRe.FindStringSubmatch(output)
	if len(lossMatches) >= 2 {
		loss, _ := strconv.ParseFloat(lossMatches[1], 64)
		packetLoss = loss
	}

	// Parse average latency
	// Example: "rtt min/avg/max/mdev = 0.234/0.567/1.234/0.123 ms"
	latencyRe := regexp.MustCompile(`rtt min/avg/max/mdev = [\d.]+/([\d.]+)/`)
	latencyMatches := latencyRe.FindStringSubmatch(output)
	if len(latencyMatches) >= 2 {
		lat, _ := strconv.ParseFloat(latencyMatches[1], 64)
		latency = lat
	}

	n.logger.Debug("Ping to %s: latency=%.2fms, packet_loss=%.2f%%", targetIP, latency, packetLoss)

	return latency, packetLoss, nil
}

func (n *NetworkCheckerImpl) testBandwidth(executor SSHExecutor, targetIP string) (float64, error) {
	// First, ensure iperf3 is installed on both nodes
	if err := n.ensureIperf3Installed(executor); err != nil {
		return 0, fmt.Errorf("failed to install iperf3: %w", err)
	}

	// Check if iperf3 server is running on target
	// Note: This requires the server to be started manually or via another mechanism
	// For now, we'll try to connect and if it fails, skip the bandwidth test

	// Run iperf3 client test (5 seconds, JSON output)
	cmd := fmt.Sprintf("iperf3 -c %s -t 5 -J 2>/dev/null", targetIP)
	output, err := executor.ExecuteCommand(cmd)
	if err != nil {
		return 0, fmt.Errorf("iperf3 client failed: %w (ensure iperf3 server is running on %s)", err, targetIP)
	}

	// Parse iperf3 JSON output
	bandwidth, err := n.parseIperf3Output(output)
	if err != nil {
		return 0, fmt.Errorf("failed to parse iperf3 output: %w", err)
	}

	n.logger.Debug("Bandwidth to %s: %.2f Mbps", targetIP, bandwidth)

	return bandwidth, nil
}

func (n *NetworkCheckerImpl) ensureIperf3Installed(executor SSHExecutor) error {
	// Check if iperf3 is installed
	_, err := executor.ExecuteCommand("which iperf3")
	if err == nil {
		return nil // Already installed
	}

	n.logger.Info("Installing iperf3")

	// Try to install iperf3
	installCmds := []string{
		"yum install -y iperf3 2>/dev/null",
		"dnf install -y iperf3 2>/dev/null",
		"apt-get update && apt-get install -y iperf3 2>/dev/null",
	}

	for _, cmd := range installCmds {
		_, err := executor.ExecuteCommand(cmd)
		if err == nil {
			// Verify installation
			_, verifyErr := executor.ExecuteCommand("which iperf3")
			if verifyErr == nil {
				n.logger.Info("iperf3 installed successfully")
				return nil
			}
		}
	}

	return fmt.Errorf("failed to install iperf3")
}

func (n *NetworkCheckerImpl) parseIperf3Output(output string) (float64, error) {
	// iperf3 JSON output structure (simplified)
	var result struct {
		End struct {
			SumSent struct {
				BitsPerSecond float64 `json:"bits_per_second"`
			} `json:"sum_sent"`
		} `json:"end"`
	}

	if err := json.Unmarshal([]byte(output), &result); err != nil {
		return 0, fmt.Errorf("failed to parse JSON: %w", err)
	}

	// Convert bits/s to Mbps
	mbps := result.End.SumSent.BitsPerSecond / 1000000
	return mbps, nil
}

func (n *NetworkCheckerImpl) evaluateResult(result *NetworkResult) (bool, string) {
	var issues []string

	// Check latency
	if result.Latency > n.thresholds.MaxNetworkLatency {
		issues = append(issues, fmt.Sprintf("Latency too high: %.2fms (max: %.2fms)",
			result.Latency, n.thresholds.MaxNetworkLatency))
	}

	// Check packet loss
	if result.PacketLoss > n.thresholds.MaxPacketLoss {
		issues = append(issues, fmt.Sprintf("Packet loss too high: %.2f%% (max: %.2f%%)",
			result.PacketLoss, n.thresholds.MaxPacketLoss))
	}

	// Check bandwidth (only if test was successful)
	if result.Bandwidth > 0 && result.Bandwidth < n.thresholds.MinBandwidthMbps {
		issues = append(issues, fmt.Sprintf("Bandwidth too low: %.2f Mbps (min: %.2f Mbps)",
			result.Bandwidth, n.thresholds.MinBandwidthMbps))
	}

	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}

	if result.Bandwidth > 0 {
		return true, fmt.Sprintf("Network quality good: Latency=%.2fms, Bandwidth=%.0fMbps, PacketLoss=%.2f%%",
			result.Latency, result.Bandwidth, result.PacketLoss)
	}

	return true, fmt.Sprintf("Network quality good: Latency=%.2fms, PacketLoss=%.2f%% (bandwidth test skipped)",
		result.Latency, result.PacketLoss)
}

// StartIperf3Server starts iperf3 server on a node (helper function)
func StartIperf3Server(executor SSHExecutor, logger Logger) error {
	// Check if server is already running
	output, err := executor.ExecuteCommand("pgrep -f 'iperf3 -s'")
	if err == nil && strings.TrimSpace(output) != "" {
		logger.Debug("iperf3 server already running")
		return nil
	}

	// Start iperf3 server in daemon mode
	cmd := "nohup iperf3 -s -D > /dev/null 2>&1 &"
	_, err = executor.ExecuteCommand(cmd)
	if err != nil {
		return fmt.Errorf("failed to start iperf3 server: %w", err)
	}

	logger.Info("iperf3 server started")
	return nil
}

// StopIperf3Server stops iperf3 server on a node (helper function)
func StopIperf3Server(executor SSHExecutor, logger Logger) error {
	cmd := "pkill -f 'iperf3 -s' 2>/dev/null || true"
	_, err := executor.ExecuteCommand(cmd)
	if err != nil {
		return fmt.Errorf("failed to stop iperf3 server: %w", err)
	}

	logger.Info("iperf3 server stopped")
	return nil
}
