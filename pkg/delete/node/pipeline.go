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
	logger.Log.Infof("[%s] pruning started", nodeName)

	// Step 1: Validate node
	logDeleteNodeDebugPhase(nodeName, 1, 7, "Validating Node")
	if err := ValidateNode(cluster, nodeName); err != nil {
		return err
	}
	logDeleteNodeDebugPhaseComplete()

	// Step 2: Get bootstrap server connection (for kubectl commands)
	bootstrapHost := cluster.GetFirstServer()
	if bootstrapHost == nil {
		return fmt.Errorf("no bootstrap server node found")
	}

	masterConn, err := clusterScope.SSHManager.Connect(bootstrapHost)
	if err != nil {
		return fmt.Errorf("failed to connect to bootstrap server: %w", err)
	}

	// Step 3: Block prune when local-path PVCs are still bound to this node.
	logDeleteNodeDebugPhase(nodeName, 2, 7, "Checking Local Storage")
	if err := ensureNoLocalPathVolumesOnNode(masterConn, nodeName); err != nil {
		return err
	}
	logDeleteNodeDebugPhaseComplete()

	// Step 4: Get node connection
	nodeHost := cluster.FindHost(nodeName)
	if nodeHost == nil {
		return fmt.Errorf("node %s not found", nodeName)
	}

	nodeConn, err := clusterScope.SSHManager.Connect(nodeHost)
	if err != nil {
		return fmt.Errorf("failed to connect to node: %w", err)
	}

	// Step 6: Drain node (with confirmation if pods exist)
	logDeleteNodeDebugPhase(nodeName, 3, 7, "Draining Node")
	if err := DrainNodeWithConfirmation(masterConn, nodeName); err != nil {
		return fmt.Errorf("failed to drain node: %w", err)
	}
	logDeleteNodeDebugPhaseComplete()

	logger.Log.Infof("[%s] cleaning cluster resources", nodeName)
	logDeleteNodeDebugPhase(nodeName, 4, 7, "Deleting Node Secret")
	if err := DeleteNodeSecret(masterConn, nodeName); err != nil {
		return err
	}
	logDeleteNodeDebugPhaseComplete()

	logDeleteNodeDebugPhase(nodeName, 5, 7, "Deleting Node from Cluster")
	if err := DeleteNodeFromCluster(masterConn, nodeName); err != nil {
		return fmt.Errorf("failed to delete node from cluster: %w", err)
	}
	logDeleteNodeDebugPhaseComplete()

	// Step 8: Stop RKE2 service
	logDeleteNodeDebugPhase(nodeName, 6, 7, "Stopping RKE2 Service")
	if err := StopRKE2Service(nodeConn, nodeName); err != nil {
		logger.Log.Warnf("Failed to stop service: %v (continuing anyway)", err)
	}
	logDeleteNodeDebugPhaseComplete()

	// Step 9: Uninstall RKE2
	logDeleteNodeDebugPhase(nodeName, 7, 7, "Uninstalling RKE2")
	nodeType := GetNodeType(cluster, nodeName)
	if err := UninstallRKE2(nodeConn, nodeName, nodeType); err != nil {
		logger.Log.Warnf("Failed to uninstall RKE2: %v (continuing anyway)", err)
	}
	logDeleteNodeDebugPhaseComplete()
	logger.Log.Success("[%s] prune completed", nodeName)

	return nil
}

func logDeleteNodeDebugPhase(nodeName string, current, total int, title string) {
	logger.Log.Debugf("[%s][%d/%d] %s", nodeName, current, total, title)
	logger.Log.Debug(strings.Repeat("-", 50))
}

func logDeleteNodeDebugPhaseComplete() {
	logger.Log.Debug("Phase completed")
}
