package node

import (
	"fmt"
	"strings"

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

// DrainNodeWithConfirmation drains the node after confirmation if pods exist
// This function:
// 1. Marks node as unschedulable (cordon)
// 2. Checks if non-DaemonSet pods exist on the node
// 3. If pods exist, prompts for confirmation before draining
// 4. If no pods, skips drain
func DrainNodeWithConfirmation(conn scope.SSHConnection, nodeName string) error {
	logger.Log.Info("=== Draining Node ===" )

	// Step 1: Cordon the node (mark as unschedulable)
	logger.Log.Info("Marking node as unschedulable...")
	cordonCmd := fmt.Sprintf("kubectl cordon %s", nodeName)
	_, stderr, err := conn.RunCommand(cordonCmd)
	if err != nil {
		logger.Log.Warnf("Failed to cordon node: %s (continuing anyway)", stderr)
	} else {
		logger.Log.Info("✓ Node marked as unschedulable")
	}

	// Step 2: Check if non-DaemonSet pods exist on the node
	logger.Log.Info("Checking for pods on node...")
	checkPodsCmd := fmt.Sprintf(
		"kubectl get pods --all-namespaces --field-selector spec.nodeName=%s -o json | "+
			"kubectl get pods --all-namespaces --field-selector spec.nodeName=%s -o custom-columns=NAME:.metadata.name,NAMESPACE:.metadata.namespace --no-headers | "+
			"while read name ns; do "+
			"  owner=$(kubectl get pod $name -n $ns -o jsonpath='{.metadata.ownerReferences[0].kind}'); "+
			"  if [ \"$owner\" != \"DaemonSet\" ]; then echo \"$ns/$name\"; fi; "+
			"done",
		nodeName, nodeName,
	)

	stdout, _, err := conn.RunCommand(checkPodsCmd)
	if err != nil {
		// Command might fail if kubectl or jq not available, continue with drain
		logger.Log.Warnf("Failed to check pods: %v (will attempt drain)", err)
		return drainNode(conn, nodeName)
	}

	podList := strings.TrimSpace(stdout)

	// Step 3: If no pods, skip drain
	if podList == "" {
		logger.Log.Info("✓ No pods to evict, skipping drain")
		return nil
	}

	// Step 4: Show pods and prompt for confirmation
	logger.Log.Info("")
	logger.Log.Warn("⚠️  WARNING: The following pods will be evicted:")
	logger.Log.Info("")
	for _, pod := range strings.Split(podList, "\n") {
		if pod != "" {
			logger.Log.Infof("  - %s", pod)
		}
	}
	logger.Log.Info("")
	fmt.Print("Continue with pod eviction? [y/N]: ")

	var response string
	fmt.Scanln(&response)

	response = strings.ToLower(strings.TrimSpace(response))
	if response != "y" {
		logger.Log.Info("Pod eviction cancelled")
		return fmt.Errorf("user cancelled drain operation")
	}

	// Step 5: Drain the node
	return drainNode(conn, nodeName)
}

// drainNode performs the actual drain operation
func drainNode(conn scope.SSHConnection, nodeName string) error {
	logger.Log.Info("Draining node (evicting pods)...")

	cmd := fmt.Sprintf(
		"kubectl drain %s --ignore-daemonsets --delete-emptydir-data --timeout=2m --force",
		nodeName,
	)

	stdout, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		logger.Log.Warnf("Drain failed: %s", stderr)
		logger.Log.Debugf("Drain stdout: %s", stdout)
		return fmt.Errorf("drain failed: %s", stderr)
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
