package node

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// DeleteNodeSecret deletes the node password secret from kube-system namespace
// This is critical to avoid "Node password rejected" errors when rejoining
func DeleteNodeSecret(conn scope.SSHConnection, nodeName string) error {
	logger.Log.Info("Deleting node password secret...")

	secretName := fmt.Sprintf("%s.node-password.rke2", nodeName)
	cmd := fmt.Sprintf("kubectl delete secret -n kube-system %s --ignore-not-found", secretName)

	_, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		return fmt.Errorf("failed to delete secret: %s", stderr)
	}

	logger.Log.Info("✓ Node password secret deleted")
	return nil
}

// DrainNode drains the node to safely evict all pods
func DrainNode(conn scope.SSHConnection, nodeName string) error {
	logger.Log.Info("Draining node (evicting pods)...")

	cmd := fmt.Sprintf(
		"kubectl drain %s --ignore-daemonsets --delete-emptydir-data --timeout=2m --force",
		nodeName,
	)

	stdout, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		logger.Log.Warnf("Drain failed (continuing anyway): %s", stderr)
		logger.Log.Debugf("Drain stdout: %s", stdout)
		// Not fatal - node might already be drained or unreachable
		return nil
	}

	logger.Log.Info("✓ Node drained")
	return nil
}

// DeleteNodeFromCluster removes the node object from Kubernetes cluster
func DeleteNodeFromCluster(conn scope.SSHConnection, nodeName string) error {
	logger.Log.Info("Deleting node from cluster...")

	cmd := fmt.Sprintf("kubectl delete node %s --ignore-not-found --timeout=30s", nodeName)

	_, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		return fmt.Errorf("failed to delete node: %s", stderr)
	}

	logger.Log.Info("✓ Node deleted from cluster")
	return nil
}
