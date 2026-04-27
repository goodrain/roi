package rke2

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rainbond/rainbond-offline-installer/internal/rke2/diagnostics"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
)

// GetStatus gets RKE2 status from a host
func GetStatus(conn Connection) (*ClusterStatus, error) {
	status := &ClusterStatus{
		Host: conn.GetHost(),
		IP:   conn.GetHost(),
	}

	// Check if RKE2 is installed
	version, _, err := conn.RunCommand("rke2 --version 2>/dev/null | head -1")
	if err != nil {
		status.Installed = false
		status.Message = "RKE2 not installed"
		return status, nil
	}

	status.Installed = true
	status.Version = strings.TrimSpace(version)

	// Check server service
	serverStatus, _, _ := conn.RunCommand(fmt.Sprintf("systemctl is-active %s 2>/dev/null", RKE2ServerService))
	if strings.TrimSpace(serverStatus) == "active" {
		status.Role = "server"
		status.Running = true

		// Get nodes info
		if nodesCount, nodesReady, err := getNodesInfo(conn); err == nil {
			status.NodesCount = nodesCount
			status.NodesReady = nodesReady
		}
	} else {
		// Check agent service
		agentStatus, _, _ := conn.RunCommand(fmt.Sprintf("systemctl is-active %s 2>/dev/null", RKE2AgentService))
		if strings.TrimSpace(agentStatus) == "active" {
			status.Role = "agent"
			status.Running = true
		} else {
			status.Running = false
			status.Message = "Service not running"
		}
	}

	return status, nil
}

// getNodesInfo gets node count and ready count from kubectl
func getNodesInfo(conn Connection) (int, int, error) {
	kubectlCmd := fmt.Sprintf("%s/kubectl --kubeconfig %s get nodes --no-headers", RKE2BinDir, RKE2KubeconfigFile)
	stdout, _, err := conn.RunCommand(kubectlCmd)
	if err != nil {
		return 0, 0, err
	}

	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	nodesCount := len(lines)
	nodesReady := 0

	for _, line := range lines {
		if strings.Contains(line, "Ready") && !strings.Contains(line, "NotReady") {
			nodesReady++
		}
	}

	return nodesCount, nodesReady, nil
}

// IsServerRunning checks if RKE2 server is running
func IsServerRunning(conn Connection) bool {
	cmd := fmt.Sprintf("systemctl is-active %s 2>/dev/null", RKE2ServerService)
	stdout, _, err := conn.RunCommand(cmd)
	return err == nil && strings.TrimSpace(stdout) == "active"
}

// IsAgentRunning checks if RKE2 agent is running
func IsAgentRunning(conn Connection) bool {
	cmd := fmt.Sprintf("systemctl is-active %s 2>/dev/null", RKE2AgentService)
	stdout, _, err := conn.RunCommand(cmd)
	return err == nil && strings.TrimSpace(stdout) == "active"
}

// IsInstalled checks if RKE2 is installed
func IsInstalled(conn Connection) bool {
	_, _, err := conn.RunCommand("which rke2 2>/dev/null")
	return err == nil
}

// GetVersion gets RKE2 version
func GetVersion(conn Connection) (string, error) {
	stdout, _, err := conn.RunCommand("rke2 --version 2>/dev/null | head -1")
	if err != nil {
		return "", fmt.Errorf("failed to get version: %w", err)
	}
	return strings.TrimSpace(stdout), nil
}

// WaitForNodes waits for a specific number of nodes to be ready
func WaitForNodes(conn Connection, expectedCount int, timeout int) error {
	ctx := diagnostics.Context{
		Operation: diagnostics.OperationUp,
		Role:      diagnostics.RoleServer,
		Host:      conn.GetHost(),
		StepTitle: "Wait cluster ready",
	}
	return waitForNodesWithReporter(conn, expectedCount, ctx, time.Duration(timeout)*time.Second, 10*time.Second, func(msg string) {
		fmt.Println(msg)
	})
}

// WaitForAdditionalServerReady waits for an additional server node to start, register, and become ready.
func WaitForAdditionalServerReady(nodeConn, clusterConn Connection, nodeName, address string, timeout int) error {
	return waitForAdditionalServerReadyWithReporter(
		nodeConn,
		clusterConn,
		nodeName,
		address,
		time.Duration(timeout)*time.Second,
		5*time.Second,
		func(msg string) {
			fmt.Println("  " + msg)
		},
	)
}

// WaitForAgentServiceReady waits for the local rke2-agent service to become active before moving on.
func WaitForAgentServiceReady(conn Connection, nodeName, address string, timeout int) error {
	ctx := diagnostics.Context{
		Operation: diagnostics.OperationUp,
		Role:      diagnostics.RoleAgent,
		Host:      nodeName,
		Address:   address,
		StepTitle: "Wait agent service active",
	}
	return waitForAgentServiceReadyWithReporter(
		conn,
		ctx,
		time.Duration(timeout)*time.Second,
		2*time.Second,
		func(msg string) {
			fmt.Println(msg)
		},
	)
}

func waitForAdditionalServerReadyWithReporter(nodeConn, clusterConn Connection, nodeName, address string, timeout, interval time.Duration, report func(string)) error {
	if report == nil {
		report = func(string) {}
	}

	reporter := logger.NewEventReporter("[WaitAdditionalServerJoin] Wait additional server join", report)
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		serviceActive := IsServerRunning(nodeConn)
		port9345Listening := commandEquals(nodeConn, "ss -lnt | grep -q ':9345 ' && echo yes || echo no", "yes")
		nodeRegistered, nodeReady, _ := getNodeRegistrationStatus(clusterConn, nodeName)

		switch {
		case !serviceActive || !port9345Listening:
			reporter.Update("server-startup", []string{
				fmt.Sprintf(
					"message: [%s] waiting for rke2-server startup: service %s, supervisor port :9345 %s",
					nodeName,
					waitLabel(serviceActive, "active", "inactive"),
					waitLabel(port9345Listening, "up", "down"),
				),
			})
		case !nodeRegistered:
			reporter.Update("node-registration", []string{
				fmt.Sprintf(
					"message: [%s] waiting for node registration: service active, supervisor port :9345 up, node registration pending",
					nodeName,
				),
			})
		case !nodeReady:
			reporter.Update("node-ready", []string{
				fmt.Sprintf("message: [%s] waiting for node readiness: node registered yes, node ready no", nodeName),
			})
		default:
			reporter.Success(fmt.Sprintf("success: [%s] server joined cluster", nodeName))
			return nil
		}

		time.Sleep(interval)
	}

	reporter.Failure(fmt.Sprintf("failed: [%s] Wait additional server join timed out", nodeName))
	for _, cmd := range diagnostics.BuildDetailCommands(diagnostics.Context{Host: nodeName, Address: address}, RKE2ServerService) {
		reporter.Emit(fmt.Sprintf("command: [%s] %s", nodeName, cmd))
	}

	return fmt.Errorf("timeout waiting for server %s to join cluster", nodeName)
}

func waitForAgentServiceReadyWithReporter(conn Connection, ctx diagnostics.Context, timeout, interval time.Duration, report func(string)) error {
	if report == nil {
		report = func(string) {}
	}

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if IsAgentRunning(conn) {
			return nil
		}
		time.Sleep(interval)
	}

	snap, _ := diagnostics.CollectAgentSnapshot(conn, ctx)
	diag := &diagnostics.Diagnosis{
		Stage: diagnostics.StageWaitServiceActive,
		PossibleCauses: []string{
			"RKE2 agent service did not become active in time.",
		},
		WhatToCheck: []string{
			"Check the rke2-agent service status and recent journal logs.",
			"Confirm registry, network, and system prerequisites on the worker node.",
		},
		DetailCommands: diagnostics.BuildDetailCommands(ctx, RKE2AgentService),
	}
	diag.EvidenceLines = append(diag.EvidenceLines, fmt.Sprintf("service_active=%t", snap.ServiceActive))
	diag.EvidenceLines = append(diag.EvidenceLines, limitedLines(snap.ServiceStatusLines, 2)...)
	diag.EvidenceLines = append(diag.EvidenceLines, limitedLines(snap.JournalHighlights, 4)...)

	report(diagnostics.RenderFailureSummary(ctx, diag))
	return diagnostics.Wrap(fmt.Errorf("timeout waiting for rke2-agent service to become active"), diagnostics.StageWaitServiceActive, ctx, diag)
}

func waitForNodesWithReporter(conn Connection, expectedCount int, ctx diagnostics.Context, timeout, interval time.Duration, report func(string)) error {
	if report == nil {
		report = func(string) {}
	}

	logger.Log.Infof("[%s] Waiting for %d nodes to be ready...", conn.GetHost(), expectedCount)
	progress := diagnostics.NewStepProgressReporter(ctx, report)
	start := time.Now()
	deadline := start.Add(timeout)

	for time.Now().Before(deadline) {
		snap, _ := diagnostics.CollectServerSnapshot(conn, ctx)
		snap.ExpectedNodes = expectedCount

		if snap.RegisteredCount >= expectedCount && snap.ReadyCount >= expectedCount {
			progress.Success(fmt.Sprintf("All %d nodes are ready", expectedCount))
			return nil
		}

		progress.Advance(diagnostics.StageWaitClusterReady, snap)

		time.Sleep(interval)
	}

	snap, _ := diagnostics.CollectServerSnapshot(conn, ctx)
	snap.ExpectedNodes = expectedCount
	diag := diagnostics.ClassifyFailure(diagnostics.StageWaitClusterReady, ctx, snap)
	diag.DetailCommands = diagnostics.BuildDetailCommands(ctx, RKE2ServerService)
	report(diagnostics.RenderFailureSummary(ctx, diag))
	return diagnostics.Wrap(fmt.Errorf("timeout waiting for nodes to be ready"), diagnostics.StageWaitClusterReady, ctx, diag)
}

func commandEquals(conn Connection, cmd, want string) bool {
	stdout, _, err := conn.RunCommand(cmd)
	return err == nil && strings.TrimSpace(stdout) == want
}

func getNodeRegistrationStatus(conn Connection, nodeName string) (registered, ready bool, err error) {
	kubectlCmd := fmt.Sprintf("%s/kubectl --kubeconfig %s get nodes --no-headers", RKE2BinDir, RKE2KubeconfigFile)
	stdout, _, err := conn.RunCommand(kubectlCmd)
	if err != nil {
		return false, false, err
	}

	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != nodeName {
			continue
		}
		registered = true
		status := fields[1]
		ready = strings.Contains(status, "Ready") && !strings.Contains(status, "NotReady")
		return registered, ready, nil
	}

	return false, false, nil
}

func waitLabel(value bool, yes, no string) string {
	if value {
		return yes
	}
	return no
}

func limitedLines(lines []string, limit int) []string {
	if limit <= 0 || len(lines) <= limit {
		return append([]string(nil), lines...)
	}
	return append([]string(nil), lines[:limit]...)
}

// PrintStatus prints cluster status in a readable format
func PrintStatus(status *ClusterStatus) {
	logger.Log.Infof("=== RKE2 Status for %s ===", status.Host)
	logger.Log.Infof("  Installed: %v", status.Installed)

	if status.Installed {
		logger.Log.Infof("  Version: %s", status.Version)
		logger.Log.Infof("  Role: %s", status.Role)
		logger.Log.Infof("  Running: %v", status.Running)

		if status.Role == "server" && status.NodesCount > 0 {
			logger.Log.Infof("  Nodes: %d/%d ready", status.NodesReady, status.NodesCount)
		}
	}

	if status.Message != "" {
		logger.Log.Infof("  Message: %s", status.Message)
	}

	logger.Log.Infof("=========================")
}

// GetNodeName gets the node name from kubectl
func GetNodeName(conn Connection, nodeIP string) (string, error) {
	kubectlCmd := fmt.Sprintf("%s/kubectl --kubeconfig %s get nodes -o wide --no-headers",
		RKE2BinDir, RKE2KubeconfigFile)
	stdout, _, err := conn.RunCommand(kubectlCmd)
	if err != nil {
		return "", fmt.Errorf("failed to get nodes: %w", err)
	}

	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) >= 6 && fields[5] == nodeIP {
			return fields[0], nil
		}
	}

	return "", fmt.Errorf("node with IP %s not found", nodeIP)
}

// LabelNode adds labels to a node
func LabelNode(conn Connection, nodeName string, labels map[string]string) error {
	for key, value := range labels {
		cmd := fmt.Sprintf("%s/kubectl --kubeconfig %s label node %s %s=%s --overwrite",
			RKE2BinDir, RKE2KubeconfigFile, nodeName, key, value)

		if _, _, err := conn.RunCommand(cmd); err != nil {
			return fmt.Errorf("failed to label node %s: %w", nodeName, err)
		}

		logger.Log.Debugf("[%s] Node %s labeled with %s=%s", conn.GetHost(), nodeName, key, value)
	}

	return nil
}

// TaintNode adds taints to a node
func TaintNode(conn Connection, nodeName string, taints []string) error {
	for _, taint := range taints {
		cmd := fmt.Sprintf("%s/kubectl --kubeconfig %s taint node %s %s --overwrite",
			RKE2BinDir, RKE2KubeconfigFile, nodeName, taint)

		if _, _, err := conn.RunCommand(cmd); err != nil {
			return fmt.Errorf("failed to taint node %s: %w", nodeName, err)
		}

		logger.Log.Debugf("[%s] Node %s tainted with %s", conn.GetHost(), nodeName, taint)
	}

	return nil
}

// CheckHealth performs basic health checks
func CheckHealth(conn Connection) error {
	checks := []struct {
		name string
		cmd  string
	}{
		{"RKE2 server service", fmt.Sprintf("systemctl is-active %s", RKE2ServerService)},
		// Note: RKE2 uses embedded containerd, not a separate systemd service
		{"API server", fmt.Sprintf("%s/kubectl --kubeconfig %s get --raw /healthz", RKE2BinDir, RKE2KubeconfigFile)},
	}

	for _, check := range checks {
		logger.Log.Debugf("[%s] Checking %s...", conn.GetHost(), check.name)
		if _, _, err := conn.RunCommand(check.cmd); err != nil {
			return fmt.Errorf("%s check failed: %w", check.name, err)
		}
	}

	logger.Log.Infof("[%s] All health checks passed", conn.GetHost())
	return nil
}

// GetClusterInfo retrieves detailed cluster information
func GetClusterInfo(conn Connection) (map[string]interface{}, error) {
	info := make(map[string]interface{})

	// Get RKE2 version
	if version, err := GetVersion(conn); err == nil {
		info["rke2_version"] = version
	}

	// Get Kubernetes version
	kubectlCmd := fmt.Sprintf("%s/kubectl --kubeconfig %s version --short 2>/dev/null | grep Server",
		RKE2BinDir, RKE2KubeconfigFile)
	if stdout, _, err := conn.RunCommand(kubectlCmd); err == nil {
		info["k8s_version"] = strings.TrimSpace(stdout)
	}

	// Get node count
	if nodesCount, nodesReady, err := getNodesInfo(conn); err == nil {
		info["nodes_total"] = nodesCount
		info["nodes_ready"] = nodesReady
	}

	// Get pod count
	podCmd := fmt.Sprintf("%s/kubectl --kubeconfig %s get pods --all-namespaces --no-headers 2>/dev/null | wc -l",
		RKE2BinDir, RKE2KubeconfigFile)
	if stdout, _, err := conn.RunCommand(podCmd); err == nil {
		if count, err := strconv.Atoi(strings.TrimSpace(stdout)); err == nil {
			info["pods_total"] = count
		}
	}

	// Get running pods
	runningCmd := fmt.Sprintf("%s/kubectl --kubeconfig %s get pods --all-namespaces --no-headers 2>/dev/null | grep Running | wc -l",
		RKE2BinDir, RKE2KubeconfigFile)
	if stdout, _, err := conn.RunCommand(runningCmd); err == nil {
		if count, err := strconv.Atoi(strings.TrimSpace(stdout)); err == nil {
			info["pods_running"] = count
		}
	}

	return info, nil
}
