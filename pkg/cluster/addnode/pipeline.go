package addnode

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/rke2"
	"github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// AddAllNodes adds all new nodes to an existing cluster
func AddAllNodes(clusterScope *scope.ClusterScope, skipConfirm bool) error {
	cluster := clusterScope.Cluster

	// Step 1: Detect cluster status
	logger.Log.Info("=== Detecting Cluster Status ===")
	detector := status.NewDetector(cluster, clusterScope.SSHManager)
	clusterStatus, err := detector.DetectClusterStatus()
	if err != nil {
		return fmt.Errorf("failed to detect cluster status: %w", err)
	}

	if !clusterStatus.Exists {
		return fmt.Errorf("cluster does not exist, please run 'roi up' first")
	}

	logger.Log.Success("✓ Cluster detected (Kubernetes %s)", clusterStatus.Version)
	logger.Log.Infof("  Existing nodes: %d", len(clusterStatus.Nodes)/2) // Divided by 2 because we store by both name and IP

	// Step 2: Calculate node differences
	logger.Log.Info("")
	logger.Log.Info("=== Calculating Node Differences ===")
	diff, err := CalculateNodeDiff(cluster, clusterStatus)
	if err != nil {
		return fmt.Errorf("failed to calculate node diff: %w", err)
	}

	if len(diff.NewNodes) == 0 {
		logger.Log.Info("No new nodes to add")
		return nil
	}

	logger.Log.Infof("New nodes to add: %d", len(diff.NewNodes))
	for _, node := range diff.NewNodes {
		roles := cluster.GetHostRoles(node.Name)
		logger.Log.Infof("  - %s (%s) [%v]", node.Name, node.InternalAddress, roles)
	}

	if len(diff.OrphanedNodes) > 0 {
		logger.Log.Warnf("Warning: %d orphaned nodes found in cluster:", len(diff.OrphanedNodes))
		for _, nodeName := range diff.OrphanedNodes {
			logger.Log.Warnf("  - %s (exists in cluster but not in config)", nodeName)
		}
	}

	// Step 2.5: Confirmation prompt
	if !skipConfirm {
		logger.Log.Info("")
		logger.Log.Infof("This will add %d new node(s) to the cluster", len(diff.NewNodes))
		fmt.Print("Continue with addition? [y/N]: ")

		var response string
		fmt.Scanln(&response)

		response = strings.ToLower(strings.TrimSpace(response))
		if response != "y" {
			logger.Log.Info("Operation cancelled")
			return nil
		}
	}

	// Step 3: Prepare system dependencies
	logger.Log.Info("")
	logger.Log.Info("=== Preparing System Dependencies ===")
	if err := PrepareSystemDependencies(clusterScope, diff.NewNodes); err != nil {
		logger.Log.Warnf("Failed to prepare dependencies: %v (continuing anyway)", err)
	}

	// Step 4: Prepare new nodes (concurrent)
	logger.Log.Info("")
	logger.Log.Info("=== Preparing New Nodes ===")
	if len(diff.NewNodes) > 1 {
		logger.Log.Infof("Preparing %d nodes concurrently...", len(diff.NewNodes))
		if err := PrepareNodesConcurrently(clusterScope, diff.NewNodes); err != nil {
			return fmt.Errorf("failed to prepare nodes: %w", err)
		}
	} else {
		for _, node := range diff.NewNodes {
			if err := PrepareNodeSystem(clusterScope, node); err != nil {
				return fmt.Errorf("failed to prepare node %s: %w", node.Name, err)
			}
		}
	}

	// Step 5: Prepare RKE2 offline artifacts
	logger.Log.Info("")
	logger.Log.Info("=== Installing RKE2 ===")
	rke2Service := rke2.NewService(cluster, "")
	if err := rke2Service.PrepareLocal(); err != nil {
		return fmt.Errorf("failed to prepare RKE2 artifacts: %w", err)
	}

	// Step 6: Install RKE2 on new nodes sequentially to keep terminal output grouped per node
	nodeSummaries := make([]NodeSummary, 0, len(diff.NewNodes))
	for i, node := range diff.NewNodes {
		logger.Log.Info("")
		logger.Log.Infof("Adding node %d/%d: %s", i+1, len(diff.NewNodes), node.Name)
		if err := installRKE2OnNode(clusterScope, node, clusterStatus); err != nil {
			nodeSummaries = append(nodeSummaries, NodeSummary{
				Name:   node.Name,
				Status: "failed",
				Stage:  "install rke2",
			})
			logger.Log.Info(renderAddNodeSummary("Add node summary", nodeSummaries))
			return fmt.Errorf("failed to install RKE2 on %s: %w", node.Name, err)
		}
		nodeSummaries = append(nodeSummaries, NodeSummary{
			Name:   node.Name,
			Status: "success",
			Stage:  "install rke2",
		})
	}

	// Step 7: Wait for nodes to be ready
	logger.Log.Info("")
	logger.Log.Info("=== Waiting for Nodes to be Ready ===")
	if err := waitForNodesReady(clusterScope, diff.NewNodes, clusterStatus); err != nil {
		for i := range nodeSummaries {
			if nodeSummaries[i].Status == "success" {
				nodeSummaries[i].Stage = "ready"
			}
		}
		logger.Log.Info(renderAddNodeSummary("Add node summary", nodeSummaries))
		return fmt.Errorf("nodes failed to become ready: %w", err)
	}

	// Step 8: Configure new nodes (labels, etc)
	logger.Log.Info("")
	logger.Log.Info("=== Configuring New Nodes ===")
	if err := configureNewNodes(clusterScope, diff.NewNodes, clusterStatus); err != nil {
		logger.Log.Warnf("Failed to configure nodes: %v", err)
	}

	for i := range nodeSummaries {
		nodeSummaries[i].Stage = ""
	}
	logger.Log.Info(renderAddNodeSummary("Add node summary", nodeSummaries))
	logger.Log.Success("✓ Successfully added %d nodes to cluster", len(diff.NewNodes))

	return nil
}

// installRKE2OnNode installs RKE2 on a node and joins it to the cluster
func installRKE2OnNode(clusterScope *scope.ClusterScope, host *v1alpha1.HostConfig, clusterStatus *status.ClusterStatus) error {
	cluster := clusterScope.Cluster

	// Determine node type based on roles
	roles := cluster.GetHostRoles(host.Name)
	hasMaster := false
	hasEtcd := false
	hasWorker := false

	for _, role := range roles {
		if role == "master" {
			hasMaster = true
		}
		if role == "etcd" {
			hasEtcd = true
		}
		if role == "worker" {
			hasWorker = true
		}
	}

	// Determine node type
	// Priority: master+etcd > etcd-only > master-only > worker
	if hasMaster && hasEtcd {
		// Full server node (master + etcd)
		logger.Log.Infof("Installing RKE2 server (master+etcd) on: %s", host.Name)
		return installMasterNode(clusterScope, host, clusterStatus)
	} else if hasEtcd && !hasMaster {
		// Etcd-only node
		logger.Log.Infof("Installing RKE2 server (etcd-only) on: %s", host.Name)
		return installEtcdNode(clusterScope, host, clusterStatus)
	} else if hasMaster && !hasEtcd {
		// Master-only node (control-plane only, no etcd)
		logger.Log.Infof("Installing RKE2 server (control-plane-only) on: %s", host.Name)
		return installMasterNode(clusterScope, host, clusterStatus)
	} else if hasWorker {
		// Worker node
		logger.Log.Infof("Installing RKE2 agent (worker) on: %s", host.Name)
		return installWorkerNode(clusterScope, host, clusterStatus)
	} else {
		return fmt.Errorf("node %s has no valid role (master, etcd, or worker)", host.Name)
	}
}

// determineNodeType determines the node type based on roles
func determineNodeType(cluster *v1alpha1.Cluster, nodeName string) string {
	if cluster.HasRole(nodeName, "etcd") || cluster.HasRole(nodeName, "master") {
		return "server"
	}
	return "agent"
}
