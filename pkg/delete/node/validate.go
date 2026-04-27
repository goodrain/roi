package node

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
)

// ValidateNode validates if the node can be safely deleted
// Prevents deletion of:
// - First master node (control plane protection)
// - All etcd nodes (data protection)
func ValidateNode(cluster *v1alpha1.Cluster, nodeName string) error {
	logger.Log.Debugf("Validating node: %s", nodeName)

	// 1. Check if node exists in configuration
	host := cluster.FindHost(nodeName)
	if host == nil {
		return fmt.Errorf("node %s not found in configuration", nodeName)
	}

	// 2. Prevent deletion of first master node
	firstMaster := cluster.GetFirstMaster()
	if firstMaster != nil && host.Name == firstMaster.Name {
		return fmt.Errorf("cannot delete first master node: %s (control plane protection)", nodeName)
	}

	// 3. Prevent deletion of etcd nodes
	if cluster.HasRole(nodeName, "etcd") {
		return fmt.Errorf("cannot delete etcd node: %s (data loss risk). To remove etcd nodes, use 'roi delete cluster'", nodeName)
	}

	logger.Log.Debug("✓ Node validation passed")
	return nil
}

// GetNodeType returns the node type (server or agent)
func GetNodeType(cluster *v1alpha1.Cluster, nodeName string) string {
	if cluster.HasRole(nodeName, "etcd") || cluster.HasRole(nodeName, "master") {
		return "server"
	}
	return "agent"
}
