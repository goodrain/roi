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

	// Get node connection for host cleanup.
	nodeHost := cluster.FindHost(nodeName)
	if nodeHost == nil {
		return fmt.Errorf("node %s not found", nodeName)
	}

	nodeConn, err := clusterScope.SSHManager.Connect(nodeHost)
	if err != nil {
		return fmt.Errorf("failed to connect to node: %w", err)
	}

	// Step 3: Drain node (with confirmation if pods exist)
	logDeleteNodeDebugPhase(nodeName, 3, 7, "Draining Node")
	if err := DrainNodeWithConfirmation(masterConn, nodeName); err != nil {
		return fmt.Errorf("failed to drain node: %w", err)
	}
	logDeleteNodeDebugPhaseComplete()

	// Step 4: Stop RKE2 before deleting cluster resources. Keeping the node
	// object and inventory entry intact on failure makes the operation retryable.
	nodeType := GetNodeType(cluster, nodeName)
	logDeleteNodeDebugPhase(nodeName, 4, 7, "Stopping RKE2 Service")
	if err := StopRKE2Service(nodeConn, nodeName); err != nil {
		return remoteCleanupFailure(nodeName, nodeType, "failed to stop RKE2 service", err)
	}
	logDeleteNodeDebugPhaseComplete()

	// Step 5: Uninstall RKE2. A missing uninstall script is accepted only when
	// the services are already inactive, allowing retries after partial success.
	logDeleteNodeDebugPhase(nodeName, 5, 7, "Uninstalling RKE2")
	if err := UninstallRKE2(nodeConn, nodeName, nodeType); err != nil {
		return remoteCleanupFailure(nodeName, nodeType, "failed to uninstall RKE2", err)
	}
	logDeleteNodeDebugPhaseComplete()

	logger.Log.Infof("[%s] cleaning cluster resources", nodeName)
	logDeleteNodeDebugPhase(nodeName, 6, 7, "Deleting Node Secret")
	if err := DeleteNodeSecret(masterConn, nodeName); err != nil {
		return err
	}
	logDeleteNodeDebugPhaseComplete()

	logDeleteNodeDebugPhase(nodeName, 7, 7, "Deleting Node from Cluster")
	if err := DeleteNodeFromCluster(masterConn, nodeName); err != nil {
		return fmt.Errorf("failed to delete node from cluster: %w", err)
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

func remoteCleanupFailure(nodeName, nodeType, action string, err error) error {
	return fmt.Errorf(
		"%s on %s; node remains cordoned and cluster configuration is unchanged; fix the target host and retry prune; to cancel, restore RKE2 if needed, run systemctl start rke2-%s on the target host, then run kubectl uncordon %s: %w",
		action,
		nodeName,
		nodeType,
		nodeName,
		err,
	)
}
