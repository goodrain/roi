package addnode

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// AddSingleNode adds a single node to an existing cluster
func AddSingleNode(clusterScope *scope.ClusterScope, nodeName string, skipConfirm bool) error {
	cluster := clusterScope.Cluster

	// Step 1: Validate node exists in config
	logger.Log.Info("=== Validating Node Configuration ===")
	nodeHost := cluster.FindHost(nodeName)
	if nodeHost == nil {
		return fmt.Errorf("node '%s' not found in cluster.yaml", nodeName)
	}

	roles := cluster.GetHostRoles(nodeName)
	if len(roles) == 0 {
		return fmt.Errorf("node '%s' has no roles assigned in cluster.yaml", nodeName)
	}

	logger.Log.Infof("Found node: %s (%s)", nodeName, nodeHost.InternalAddress)
	logger.Log.Infof("  Roles: %v", roles)

	// Step 2: Detect cluster status
	logger.Log.Info("")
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

	// Step 3: Check if node already exists
	_, existsByName := clusterStatus.Nodes[nodeName]
	_, existsByIP := clusterStatus.Nodes[nodeHost.InternalAddress]

	if existsByName || existsByIP {
		return fmt.Errorf("node '%s' already exists in the cluster", nodeName)
	}

	logger.Log.Info("")
	logger.Log.Infof("✓ Node '%s' is not in cluster, ready to add", nodeName)

	// Step 4: Confirmation prompt
	if !skipConfirm {
		logger.Log.Info("")
		logger.Log.Infof("This will add node '%s' with roles %v to the cluster", nodeName, roles)
		fmt.Print("Continue with addition? [y/N]: ")

		var response string
		fmt.Scanln(&response)

		response = strings.ToLower(strings.TrimSpace(response))
		if response != "y" {
			logger.Log.Info("Operation cancelled")
			return nil
		}
	}

	// Step 5: Prepare system dependencies
	logger.Log.Info("")
	logger.Log.Info("=== Preparing System Dependencies ===")
	if err := PrepareSystemDependencies(clusterScope, []*v1alpha1.HostConfig{nodeHost}); err != nil {
		logger.Log.Warnf("Failed to prepare dependencies: %v (continuing anyway)", err)
	}

	// Step 6: Prepare node
	logger.Log.Info("")
	logger.Log.Info("=== Preparing Node ===")
	if err := PrepareNodeSystem(clusterScope, nodeHost); err != nil {
		return fmt.Errorf("failed to prepare node: %w", err)
	}

	// Step 7: Install RKE2
	logger.Log.Info("")
	logger.Log.Info("=== Installing RKE2 ===")
	if err := installRKE2OnNode(clusterScope, nodeHost, clusterStatus); err != nil {
		logger.Log.Info(renderAddNodeSummary("Add node summary", []NodeSummary{
			{Name: nodeName, Status: "failed", Stage: "install rke2"},
		}))
		return fmt.Errorf("failed to install RKE2: %w", err)
	}

	// Step 8: Wait for node to be ready
	logger.Log.Info("")
	logger.Log.Info("=== Waiting for Node to be Ready ===")
	if err := waitForNodesReady(clusterScope, []*v1alpha1.HostConfig{nodeHost}, clusterStatus); err != nil {
		logger.Log.Info(renderAddNodeSummary("Add node summary", []NodeSummary{
			{Name: nodeName, Status: "failed", Stage: "wait node ready"},
		}))
		return fmt.Errorf("node failed to become ready: %w", err)
	}

	// Step 9: Configure node
	logger.Log.Info("")
	logger.Log.Info("=== Configuring Node ===")
	if err := configureNewNodes(clusterScope, []*v1alpha1.HostConfig{nodeHost}, clusterStatus); err != nil {
		logger.Log.Warnf("Failed to configure node: %v", err)
	}

	logger.Log.Info(renderAddNodeSummary("Add node summary", []NodeSummary{
		{Name: nodeName, Status: "success"},
	}))
	logger.Log.Success("✓ Successfully added node '%s' to cluster", nodeName)

	return nil
}
