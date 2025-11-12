package rainbond

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const (
	DefaultReleaseName = "rainbond"
	DefaultNamespace   = "rbd-system"
	KubeconfigPath     = "/etc/rancher/rke2/rke2.yaml"
)

// UninstallRainbond uninstalls Rainbond from the cluster
// force: if true, deletes namespace and all data
func UninstallRainbond(clusterScope *scope.ClusterScope, force bool) error {
	cluster := clusterScope.Cluster

	// Step 1: Get master connection
	masterHost := cluster.GetFirstMaster()
	if masterHost == nil {
		return fmt.Errorf("no master node found")
	}

	logger.Log.Infof("Connecting to master node: %s", masterHost.Name)
	masterConn, err := clusterScope.SSHManager.Connect(masterHost)
	if err != nil {
		return fmt.Errorf("failed to connect to master: %w", err)
	}

	// Step 2: Check if Rainbond is installed
	logger.Log.Info("Checking Rainbond installation...")
	installed, err := checkRainbondInstalled(masterConn)
	if err != nil {
		return fmt.Errorf("failed to check rainbond installation: %w", err)
	}

	if !installed {
		logger.Log.Info("Rainbond is not installed, nothing to uninstall")
		return nil
	}

	// Step 3: Uninstall Helm release
	if err := uninstallHelmRelease(masterConn); err != nil {
		return fmt.Errorf("failed to uninstall helm release: %w", err)
	}

	// Step 4: Force deletion - remove namespace
	if force {
		if err := deleteNamespace(masterConn); err != nil {
			logger.Log.Warnf("Failed to delete namespace: %v (continuing anyway)", err)
		}
	}

	// Step 5: Clean up local Helm configuration
	if err := cleanupHelmConfig(masterConn); err != nil {
		logger.Log.Warnf("Failed to cleanup helm config: %v (continuing anyway)", err)
	}

	return nil
}

// checkRainbondInstalled checks if Rainbond Helm release exists
func checkRainbondInstalled(conn scope.SSHConnection) (bool, error) {
	cmd := fmt.Sprintf("KUBECONFIG=%s helm list -n %s -o json | grep -q '%s'",
		KubeconfigPath, DefaultNamespace, DefaultReleaseName)

	_, _, err := conn.RunCommand(cmd)
	if err != nil {
		// If command fails (no release found), return false
		return false, nil
	}

	return true, nil
}

// uninstallHelmRelease uninstalls the Rainbond Helm release
func uninstallHelmRelease(conn scope.SSHConnection) error {
	logger.Log.Info("Uninstalling Rainbond Helm release...")

	// Use helm CLI directly for simplicity
	cmd := fmt.Sprintf("KUBECONFIG=%s helm uninstall %s -n %s --wait --timeout 5m",
		KubeconfigPath, DefaultReleaseName, DefaultNamespace)

	stdout, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		return fmt.Errorf("helm uninstall failed: %s", stderr)
	}

	logger.Log.Debugf("Helm uninstall output: %s", stdout)
	logger.Log.Info("✓ Rainbond Helm release uninstalled")

	return nil
}

// deleteNamespace deletes the Rainbond namespace
func deleteNamespace(conn scope.SSHConnection) error {
	logger.Log.Infof("Deleting namespace: %s", DefaultNamespace)

	cmd := fmt.Sprintf("KUBECONFIG=%s kubectl delete namespace %s --timeout=5m --ignore-not-found",
		KubeconfigPath, DefaultNamespace)

	stdout, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		return fmt.Errorf("failed to delete namespace: %s", stderr)
	}

	logger.Log.Debugf("Namespace deletion output: %s", stdout)
	logger.Log.Infof("✓ Namespace %s deleted", DefaultNamespace)

	return nil
}

// cleanupHelmConfig removes Helm-related configuration files
func cleanupHelmConfig(conn scope.SSHConnection) error {
	logger.Log.Info("Cleaning up Helm configuration...")

	// Remove Helm cache for this release (optional)
	cmd := "rm -rf ~/.cache/helm/repository/rainbond-* 2>/dev/null || true"
	conn.RunCommand(cmd)

	logger.Log.Info("✓ Helm configuration cleaned")
	return nil
}
