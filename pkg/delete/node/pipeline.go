package node

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// DeleteNode executes the node deletion pipeline
// purge: if true, completely removes RKE2 and all data
//
//	if false, only removes from cluster but keeps RKE2 installed
func DeleteNode(clusterScope *scope.ClusterScope, nodeName string, purge bool) error {
	cluster := clusterScope.Cluster

	// Step 1: Validate node
	if err := ValidateNode(cluster, nodeName); err != nil {
		return err
	}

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

	// Step 4: Delete node password secret (always - critical for rejoining)
	if err := DeleteNodeSecret(masterConn, nodeName); err != nil {
		logger.Log.Warnf("Failed to delete secret: %v (continuing anyway)", err)
	}

	// Step 5: Drain node
	if err := DrainNode(masterConn, nodeName); err != nil {
		logger.Log.Warnf("Failed to drain node: %v (continuing anyway)", err)
	}

	// Step 6: Delete node from cluster
	if err := DeleteNodeFromCluster(masterConn, nodeName); err != nil {
		logger.Log.Warnf("Failed to delete node from cluster: %v (continuing anyway)", err)
	}

	// Step 7: Stop RKE2 service
	if err := StopRKE2Service(nodeConn); err != nil {
		logger.Log.Warnf("Failed to stop service: %v (continuing anyway)", err)
	}

	// Step 8: Purge mode - uninstall and cleanup
	if purge {
		logger.Log.Info("=== Purging RKE2 and data ===")

		nodeType := GetNodeType(cluster, nodeName)
		if err := UninstallRKE2(nodeConn, nodeType); err != nil {
			logger.Log.Warnf("Failed to uninstall RKE2: %v (continuing anyway)", err)
		}

		if err := CleanupSystem(nodeConn); err != nil {
			logger.Log.Warnf("Failed to cleanup system: %v (continuing anyway)", err)
		}

		logger.Log.Success("✓ Node completely removed")
	} else {
		logger.Log.Success("✓ Node deleted from cluster (RKE2 still installed)")
		logger.Log.Info("")
		logger.Log.Info("The node has been removed from the cluster but RKE2 is still installed.")
		logger.Log.Info("To rejoin this node:")
		logger.Log.Info("  1. Update cluster.yaml if needed")
		logger.Log.Info("  2. Run: roi up")
		logger.Log.Info("")
		logger.Log.Info("To completely remove RKE2:")
		logger.Log.Infof("  roi delete node %s --purge", nodeName)
	}

	return nil
}
