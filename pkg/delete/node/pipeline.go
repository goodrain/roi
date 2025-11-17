package node

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// DeleteNode executes the node deletion pipeline
// Completely removes the node from cluster and uninstalls RKE2
func DeleteNode(clusterScope *scope.ClusterScope, nodeName string) error {
	cluster := clusterScope.Cluster

	// Step 1: Validate node
	logger.Log.Info("[1/6] Validating Node")
	logger.Log.Info(strings.Repeat("-", 50))
	if err := ValidateNode(cluster, nodeName); err != nil {
		return err
	}
	logger.Log.Success("Phase completed\n")

	// Step 2: Get master connection (for kubectl commands)
	masterHost := cluster.GetFirstMaster()
	if masterHost == nil {
		return fmt.Errorf("no master node found")
	}

	masterConn, err := clusterScope.SSHManager.Connect(masterHost)
	if err != nil {
		return fmt.Errorf("failed to connect to master: %w", err)
	}

	// Step 3: Get node connection
	nodeHost := cluster.FindHost(nodeName)
	if nodeHost == nil {
		return fmt.Errorf("node %s not found", nodeName)
	}

	nodeConn, err := clusterScope.SSHManager.Connect(nodeHost)
	if err != nil {
		return fmt.Errorf("failed to connect to node: %w", err)
	}

	// Step 4: Delete node password secret
	logger.Log.Info("[2/6] Deleting Node Secret")
	logger.Log.Info(strings.Repeat("-", 50))
	if err := DeleteNodeSecret(masterConn, nodeName); err != nil {
		logger.Log.Warnf("Failed to delete secret: %v (continuing anyway)", err)
	}
	logger.Log.Success("Phase completed\n")

	// Step 5: Drain node (with confirmation if pods exist)
	logger.Log.Info("[3/6] Draining Node")
	logger.Log.Info(strings.Repeat("-", 50))
	if err := DrainNodeWithConfirmation(masterConn, nodeName); err != nil {
		logger.Log.Warnf("Failed to drain node: %v (continuing anyway)", err)
	}
	logger.Log.Success("Phase completed\n")

	// Step 6: Delete node from cluster
	logger.Log.Info("[4/6] Deleting Node from Cluster")
	logger.Log.Info(strings.Repeat("-", 50))
	if err := DeleteNodeFromCluster(masterConn, nodeName); err != nil {
		logger.Log.Warnf("Failed to delete node from cluster: %v (continuing anyway)", err)
	}
	logger.Log.Success("Phase completed\n")

	// Step 7: Stop RKE2 service
	logger.Log.Info("[5/6] Stopping RKE2 Service")
	logger.Log.Info(strings.Repeat("-", 50))
	if err := StopRKE2Service(nodeConn); err != nil {
		logger.Log.Warnf("Failed to stop service: %v (continuing anyway)", err)
	}
	logger.Log.Success("Phase completed\n")

	// Step 8: Uninstall RKE2
	logger.Log.Info("[6/6] Uninstalling RKE2")
	logger.Log.Info(strings.Repeat("-", 50))
	nodeType := GetNodeType(cluster, nodeName)
	if err := UninstallRKE2(nodeConn, nodeType); err != nil {
		logger.Log.Warnf("Failed to uninstall RKE2: %v (continuing anyway)", err)
	}
	logger.Log.Success("Phase completed")

	return nil
}
