package addnode

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/optimize"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// AddSingleNode adds a single node to an existing cluster
func AddSingleNode(clusterScope *scope.ClusterScope, nodeName string, skipConfirm bool) error {
	cluster := clusterScope.Cluster

	// Step 1: Validate node exists in config
	logAddNodeSection("Validating Node Configuration")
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
	logAddNodeSection("Detecting Cluster Status")
	clusterStatus, err := detectClusterStatusStep(cluster, clusterScope.SSHManager)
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

	logger.Log.Infof("✓ Node '%s' is not in cluster, ready to add", nodeName)
	if err := validateCalicoVersionStep(clusterScope); err != nil {
		return err
	}

	logAddNodeSection("Validating Node Architectures")
	if err := validateAddNodeArchitectureStep(clusterScope, []*v1alpha1.HostConfig{nodeHost}, clusterStatus, clusterScopeMultiArch(clusterScope)); err != nil {
		return fmt.Errorf("failed to validate node architectures: %w", err)
	}
	logAddNodeSection("Validating Etcd Disk IO")
	if err := validateAddNodeDiskIOStep(clusterScope, []*v1alpha1.HostConfig{nodeHost}); err != nil {
		return fmt.Errorf("failed to validate node disk IO: %w", err)
	}
	affectedAppArmorNodes, err := inspectAddNodeAppArmorStep(clusterScope, []*v1alpha1.HostConfig{nodeHost})
	if err != nil {
		return fmt.Errorf("failed to inspect AppArmor compatibility on node %s: %w", nodeName, err)
	}
	if len(affectedAppArmorNodes) > 0 {
		fmt.Print(optimize.FormatAppArmorPlanNotice(affectedAppArmorNodes))
	}

	// Step 4: Confirmation prompt
	if !skipConfirm {
		logger.Log.Infof("This will add node '%s' with roles %v to the cluster", nodeName, roles)
		fmt.Print("Continue with addition? [y/N]: ")

		var response string
		if _, err := fmt.Scanln(&response); err != nil {
			logger.Log.Info("Operation cancelled")
			return ErrOperationCancelled
		}

		response = strings.ToLower(strings.TrimSpace(response))
		if response != "y" && response != "yes" {
			logger.Log.Info("Operation cancelled")
			return ErrOperationCancelled
		}
	}

	// Step 5: Prepare system dependencies
	logAddNodeSection("Preparing System Dependencies")
	if err := prepareSystemDependenciesStep(clusterScope, []*v1alpha1.HostConfig{nodeHost}); err != nil {
		logger.Log.Warnf("Failed to prepare dependencies: %v (continuing anyway)", err)
	}

	// Step 6: Prepare node
	logAddNodeSection("Preparing Node")
	if err := prepareNodeSystemStep(clusterScope, nodeHost); err != nil {
		return fmt.Errorf("failed to prepare node: %w", err)
	}

	// Step 7: Install RKE2
	logAddNodeNodePhase(nodeName, 1, 1, "Installing RKE2")
	if err := installNodeStep(clusterScope, nodeHost, clusterStatus, ""); err != nil {
		logger.Log.Info(renderAddNodeSummary("Add node summary", []NodeSummary{
			{Name: nodeName, Status: "failed", Stage: "install rke2"},
		}))
		return fmt.Errorf("failed to install RKE2: %w", err)
	}

	// Step 8: Wait for node to be ready
	logAddNodeSection("Waiting for Node to be Ready")
	if err := waitNodesReadyStep(clusterScope, []*v1alpha1.HostConfig{nodeHost}, clusterStatus); err != nil {
		logger.Log.Info(renderAddNodeSummary("Add node summary", []NodeSummary{
			{Name: nodeName, Status: "failed", Stage: "wait node ready"},
		}))
		return fmt.Errorf("node failed to become ready: %w", err)
	}

	// Step 9: Configure node
	logAddNodeSection("Configuring Node")
	if err := configureNodesStep(clusterScope, []*v1alpha1.HostConfig{nodeHost}, clusterStatus); err != nil {
		logger.Log.Warnf("Failed to configure node: %v", err)
	}

	logger.Log.Info(renderAddNodeSummary("Add node summary", []NodeSummary{
		{Name: nodeName, Status: "success"},
	}))
	logger.Log.Success("✓ Successfully added node '%s' to cluster", nodeName)

	return nil
}
