package addnode

import (
	"fmt"
	"strings"
	"time"

	"github.com/rainbond/rainbond-offline-installer/internal/rke2"
	"github.com/rainbond/rainbond-offline-installer/internal/rke2/diagnostics"
	"github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

var (
	waitForWorkerNodesReadyStep = waitForWorkerNodesReadyClusterFirst
	waitForNodesReadyLegacyStep = waitForNodesReadyLegacy
)

// installWorkerNode installs RKE2 agent on a worker node
func installWorkerNode(clusterScope *scope.ClusterScope, host *v1alpha1.HostConfig, clusterStatus *status.ClusterStatus, packageMode string) error {
	cluster := clusterScope.Cluster

	conn, err := clusterScope.SSHManager.Connect(host)
	if err != nil {
		return fmt.Errorf("failed to connect: %w", err)
	}

	// Create RKE2 service
	rke2Service := rke2.NewService(cluster, packageMode, clusterScopeMultiArch(clusterScope))

	// Server URL for joining
	serverURL := clusterStatus.APIServerEndpoint

	// Step 1: Install RKE2 agent
	logger.Log.Infof("  Installing RKE2 agent on %s...", host.Name)
	if err := rke2Service.InstallAgent(conn, host, serverURL); err != nil {
		return fmt.Errorf("failed to install agent: %w", err)
	}

	logger.Log.Success("✓ RKE2 agent installed on %s", host.Name)
	return nil
}

// waitForNodesReady waits for nodes to become ready in the cluster
func waitForNodesReady(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *status.ClusterStatus) error {
	workerNodes := make([]*v1alpha1.HostConfig, 0, len(nodes))
	for _, node := range nodes {
		if clusterScope.Cluster.HasRole(node.Name, "worker") &&
			!clusterScope.Cluster.HasRole(node.Name, "master") &&
			!clusterScope.Cluster.HasRole(node.Name, "etcd") {
			workerNodes = append(workerNodes, node)
		}
	}
	if len(workerNodes) > 0 && len(workerNodes) == len(nodes) {
		return waitForWorkerNodesReadyStep(clusterScope, workerNodes)
	}
	return waitForNodesReadyLegacyStep(clusterScope, nodes, clusterStatus)
}

func waitForWorkerNodesReadyClusterFirst(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
	masterHost := clusterScope.Cluster.GetFirstMaster()
	masterConn, err := clusterScope.SSHManager.Connect(masterHost)
	if err != nil {
		return fmt.Errorf("failed to connect to master: %w", err)
	}

	adapter := rke2.NewConnection(masterConn.(*scope.SSHConnectionImpl), masterHost.Name)
	return waitForWorkerNodesReadyClusterFirstWithReporter(
		adapter,
		nodes,
		10*time.Minute,
		10*time.Second,
		func(host *v1alpha1.HostConfig) (rke2.Connection, error) {
			nodeConn, err := clusterScope.SSHManager.Connect(host)
			if err != nil {
				return nil, err
			}
			return rke2.NewConnection(nodeConn.(*scope.SSHConnectionImpl), host.Name), nil
		},
		func(msg string) {
			fmt.Println(msg)
		},
	)
}

func waitForWorkerNodesReadyClusterFirstWithReporter(clusterConn rke2.Connection, workers []*v1alpha1.HostConfig, timeout, interval time.Duration, connect func(*v1alpha1.HostConfig) (rke2.Connection, error), report func(string)) error {
	if report == nil {
		report = func(string) {}
	}

	workerNames := make([]string, 0, len(workers))
	targetNodes := make(map[string]struct{}, len(workers))
	for _, worker := range workers {
		workerNames = append(workerNames, worker.Name)
		targetNodes[worker.Name] = struct{}{}
	}

	ctx := diagnostics.Context{
		Operation: diagnostics.OperationAddNode,
		Role:      diagnostics.RoleServer,
		Host:      clusterConn.GetHost(),
		StepTitle: "Wait added workers ready",
	}
	progress := diagnostics.NewStepProgressReporter(ctx, report)
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		snap, err := collectWorkerClusterSnapshot(clusterConn, workerNames, targetNodes)
		if err == nil {
			if snap.RegisteredCount >= len(workerNames) && snap.ReadyCount >= len(workerNames) {
				progress.Success(fmt.Sprintf("All %d worker nodes are ready", len(workerNames)))
				return nil
			}
			progress.Advance(diagnostics.StageWaitClusterReady, snap)
		}
		time.Sleep(interval)
	}

	reports, err := rke2.RenderWorkerFailureReports(clusterConn, workers, connect, ctx.StepTitle)
	if err == nil {
		for _, failureReport := range reports {
			report(failureReport)
		}
	}

	return fmt.Errorf("timeout waiting for worker nodes to be ready")
}

func waitForNodesReadyLegacy(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *status.ClusterStatus) error {
	masterHost := clusterScope.Cluster.GetFirstMaster()
	masterConn, err := clusterScope.SSHManager.Connect(masterHost)
	if err != nil {
		return fmt.Errorf("failed to connect to master: %w", err)
	}

	timeout := 5 * time.Minute
	checkInterval := 10 * time.Second
	startTime := time.Now()

	logger.Log.Infof("Waiting for %d nodes to be ready (timeout: %v)...", len(nodes), timeout)

	for {
		if time.Since(startTime) > timeout {
			for _, node := range nodes {
				ctx, snap := collectAddNodeWaitSnapshot(clusterScope, masterConn, node)
				if snap.NodeReady {
					continue
				}
				stage := determineAddNodeWaitStage(snap)
				diag := diagnostics.ClassifyFailure(stage, ctx, snap)
				diag.DetailCommands = diagnostics.BuildDetailCommands(ctx, addNodeServiceName(ctx.Role))
				fmt.Println(diagnostics.RenderFailureSummary(ctx, diag))
				return diagnostics.Wrap(fmt.Errorf("timeout waiting for node %s to be ready", node.Name), stage, ctx, diag)
			}
			return fmt.Errorf("timeout waiting for nodes to be ready")
		}

		allReady := true
		for _, node := range nodes {
			ctx, snap := collectAddNodeWaitSnapshot(clusterScope, masterConn, node)
			stage := determineAddNodeWaitStage(snap)
			fmt.Println(diagnostics.RenderProgress(ctx, stage, snap, time.Since(startTime)))
			if !snap.NodeReady {
				allReady = false
			}
		}

		if allReady {
			logger.Log.Success("✓ All nodes are ready")
			return nil
		}

		time.Sleep(checkInterval)
	}
}

// configureNewNodes configures labels and other settings for new nodes
func configureNewNodes(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *status.ClusterStatus) error {
	cluster := clusterScope.Cluster
	masterHost := cluster.GetFirstMaster()
	masterConn, err := clusterScope.SSHManager.Connect(masterHost)
	if err != nil {
		return fmt.Errorf("failed to connect to master: %w", err)
	}

	adapter := rke2.NewConnection(masterConn.(*scope.SSHConnectionImpl), masterHost.Name)

	for _, node := range nodes {
		logger.Log.Infof("Configuring node: %s", node.Name)

		// Add worker label
		labels := map[string]string{
			"node-role.kubernetes.io/worker": "true",
		}

		if err := rke2.LabelNode(adapter, node.Name, labels); err != nil {
			logger.Log.Warnf("Failed to label node %s: %v", node.Name, err)
			continue
		}

		logger.Log.Infof("✓ Node %s configured", node.Name)
	}

	return nil
}

func collectAddNodeWaitSnapshot(clusterScope *scope.ClusterScope, masterConn scope.SSHConnection, node *v1alpha1.HostConfig) (diagnostics.Context, diagnostics.ProbeSnapshot) {
	ctx := diagnostics.Context{
		Operation: diagnostics.OperationAddNode,
		Host:      node.Name,
		Address:   node.Address,
		User:      node.User,
		StepTitle: fmt.Sprintf("Add node: %s", node.Name),
	}

	if clusterScope.Cluster.HasRole(node.Name, "master") || clusterScope.Cluster.HasRole(node.Name, "etcd") {
		ctx.Role = diagnostics.RoleServer
	} else {
		ctx.Role = diagnostics.RoleAgent
	}

	var snap diagnostics.ProbeSnapshot
	if nodeConn, err := clusterScope.SSHManager.Connect(node); err == nil {
		adapter := rke2.NewConnection(nodeConn.(*scope.SSHConnectionImpl), node.Name)
		if ctx.Role == diagnostics.RoleServer {
			snap, _ = diagnostics.CollectServerSnapshot(adapter, ctx)
		} else {
			snap, _ = diagnostics.CollectAgentSnapshot(adapter, ctx)
		}
	}

	cmd := fmt.Sprintf("KUBECONFIG=%s /var/lib/rancher/rke2/bin/kubectl get node %s -o jsonpath='{.status.conditions[?(@.type==\"Ready\")].status}' 2>/dev/null",
		status.KubeconfigPath, node.Name)
	stdout, _, err := masterConn.RunCommand(cmd)
	if err == nil && stdout != "" {
		snap.NodeRegistered = true
		snap.NodeReady = stdout == "True"
	} else {
		snap.NodeRegistered = false
		snap.NodeReady = false
	}

	return ctx, snap
}

func determineAddNodeWaitStage(snap diagnostics.ProbeSnapshot) diagnostics.Stage {
	if !snap.NodeRegistered {
		return diagnostics.StageWaitNodeRegistered
	}
	return diagnostics.StageWaitNodeReady
}

func addNodeServiceName(role diagnostics.Role) string {
	if role == diagnostics.RoleAgent {
		return rke2.RKE2AgentService
	}
	return rke2.RKE2ServerService
}

func collectWorkerClusterSnapshot(clusterConn rke2.Connection, workerNames []string, targetNodes map[string]struct{}) (diagnostics.ProbeSnapshot, error) {
	snap := diagnostics.ProbeSnapshot{
		ExpectedNodes: len(workerNames),
		ReasonCounts:  make(map[string]int),
	}

	readiness, err := rke2.GetNodeReadiness(clusterConn, workerNames)
	if err != nil {
		return snap, err
	}

	for _, workerName := range workerNames {
		state := readiness[workerName]
		if state.Registered {
			snap.RegisteredCount++
		}
		if state.Ready {
			snap.ReadyCount++
			continue
		}
		snap.NotReadyNodes = append(snap.NotReadyNodes, workerName)
	}

	podCmd := fmt.Sprintf("%s/kubectl --kubeconfig %s get pods -n kube-system -o wide --no-headers", rke2.RKE2BinDir, rke2.RKE2KubeconfigFile)
	stdout, _, err := clusterConn.RunCommand(podCmd)
	if err != nil {
		return snap, nil
	}

	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 7 {
			continue
		}
		nodeName := fields[6]
		if _, ok := targetNodes[nodeName]; !ok {
			continue
		}

		pod := diagnostics.PodStatus{
			Name:   fields[0],
			Status: fields[2],
			Reason: fields[2],
		}
		snap.KubeSystemTotalPods++
		if isTargetPodReady(fields[1], fields[2]) {
			pod.Ready = true
			snap.KubeSystemReadyPods++
			continue
		}

		snap.NotReadyPods = append(snap.NotReadyPods, pod)
		snap.ReasonCounts[pod.Reason]++
	}

	return snap, nil
}

func isTargetPodReady(readyColumn, status string) bool {
	if status == "Completed" {
		return true
	}
	parts := strings.SplitN(readyColumn, "/", 2)
	if len(parts) != 2 {
		return false
	}
	return parts[0] == parts[1]
}
