package node

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/rke2"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

func kubectlCommand(args string) string {
	return fmt.Sprintf("%s/kubectl --kubeconfig %s %s", rke2.RKE2BinDir, rke2.RKE2KubeconfigFile, strings.TrimSpace(args))
}

// DeleteNodeSecret deletes the node password secret from kube-system namespace
// This is critical to avoid "Node password rejected" errors when rejoining
func DeleteNodeSecret(conn scope.SSHConnection, nodeName string) error {
	logger.Log.Debug("Deleting node password secret...")

	secretName := fmt.Sprintf("%s.node-password.rke2", nodeName)
	cmd := kubectlCommand(fmt.Sprintf("delete secret -n kube-system %s --ignore-not-found", secretName))

	_, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		return commandError("failed to delete secret", stderr, err)
	}

	logger.Log.Infof("[%s] removed node password secret", nodeName)
	return nil
}

// DrainNodeWithConfirmation drains the node after confirmation if pods exist
// This function:
// 1. Marks node as unschedulable (cordon)
// 2. Checks if non-DaemonSet pods exist on the node
// 3. If pods exist, prompts for confirmation before draining
// 4. If no pods, skips drain
func DrainNodeWithConfirmation(conn scope.SSHConnection, nodeName string) error {
	logger.Log.Infof("[%s] evicting pods from node", nodeName)

	// Step 1: Cordon the node (mark as unschedulable)
	logger.Log.Debug("Marking node as unschedulable...")
	cordonCmd := kubectlCommand(fmt.Sprintf("cordon %s", nodeName))
	_, stderr, err := conn.RunCommand(cordonCmd)
	if err != nil {
		return commandError("failed to cordon node", stderr, err)
	} else {
		logger.Log.Debug("✓ Node marked as unschedulable")
	}

	// Step 2: Check if non-DaemonSet pods exist on the node
	logger.Log.Debug("Checking for pods on node...")
	checkPodsCmd := fmt.Sprintf(
		"%s | "+
			"%s | "+
			"while read name ns; do "+
			"  owner=$(%s); "+
			"  if [ \"$owner\" != \"DaemonSet\" ]; then echo \"$ns/$name\"; fi; "+
			"done",
		kubectlCommand(fmt.Sprintf("get pods --all-namespaces --field-selector spec.nodeName=%s -o json", nodeName)),
		kubectlCommand(fmt.Sprintf("get pods --all-namespaces --field-selector spec.nodeName=%s -o custom-columns=NAME:.metadata.name,NAMESPACE:.metadata.namespace --no-headers", nodeName)),
		kubectlCommand("get pod $name -n $ns -o jsonpath='{.metadata.ownerReferences[0].kind}'"),
	)

	stdout, stderr, err := conn.RunCommand(checkPodsCmd)
	if err != nil {
		return commandError("failed to check pods", stderr, err)
	}

	podList := strings.TrimSpace(stdout)

	// Step 3: If no pods, skip drain
	if podList == "" {
		logger.Log.Infof("[%s] no pods need eviction", nodeName)
		return nil
	}

	// Step 4: Show pods and prompt for confirmation
	logger.Log.Infof("[%s] pods to evict:", nodeName)
	for _, pod := range strings.Split(podList, "\n") {
		if pod != "" {
			logger.Log.Infof("[%s]   - %s", nodeName, pod)
		}
	}
	fmt.Print("Continue with pod eviction? [y/N]: ")

	var response string
	fmt.Scanln(&response)

	response = strings.ToLower(strings.TrimSpace(response))
	if response != "y" {
		logger.Log.Infof("[%s] pod eviction cancelled", nodeName)
		return fmt.Errorf("user cancelled drain operation")
	}

	// Step 5: Drain the node
	return drainNode(conn, nodeName)
}

// drainNode performs the actual drain operation
func drainNode(conn scope.SSHConnection, nodeName string) error {
	logger.Log.Debug("Draining node (evicting pods)...")

	cmd := fmt.Sprintf(
		"drain %s --ignore-daemonsets --delete-emptydir-data --timeout=2m --force",
		nodeName,
	)

	stdout, stderr, err := conn.RunCommand(kubectlCommand(cmd))
	if err != nil {
		logger.Log.Warnf("Drain failed: %s", stderr)
		logger.Log.Debugf("Drain stdout: %s", stdout)
		return commandError("drain failed", stderr, err)
	}

	logger.Log.Infof("[%s] pod eviction completed", nodeName)
	return nil
}

// DeleteNodeFromCluster removes the node object from Kubernetes cluster
func DeleteNodeFromCluster(conn scope.SSHConnection, nodeName string) error {
	logger.Log.Debug("Deleting node from cluster...")

	cmd := kubectlCommand(fmt.Sprintf("delete node %s --ignore-not-found --timeout=30s", nodeName))

	_, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		return commandError("failed to delete node", stderr, err)
	}

	logger.Log.Infof("[%s] removed Kubernetes node object", nodeName)
	return nil
}

func commandError(prefix, stderr string, err error) error {
	stderr = strings.TrimSpace(stderr)
	if stderr != "" {
		return fmt.Errorf("%s: %s", prefix, stderr)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", prefix, err)
	}
	return fmt.Errorf("%s", prefix)
}
