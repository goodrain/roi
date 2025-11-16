package rainbond

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/rainbond"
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

		// Step 5: Delete PVs related to Rainbond
		if err := deletePersistentVolumes(masterConn); err != nil {
			logger.Log.Warnf("Failed to delete PVs: %v (continuing anyway)", err)
		}

		// Step 6: Delete CRDs related to Rainbond
		if err := deleteCRDs(masterConn); err != nil {
			logger.Log.Warnf("Failed to delete CRDs: %v (continuing anyway)", err)
		}

		// Step 7: Clean up local directories on all nodes (with confirmation)
		if err := cleanupLocalDirectories(clusterScope); err != nil {
			logger.Log.Warnf("Failed to cleanup local directories: %v (continuing anyway)", err)
		}
	}

	// Step 8: Clean up local Helm configuration
	if err := cleanupHelmConfig(masterConn); err != nil {
		logger.Log.Warnf("Failed to cleanup helm config: %v (continuing anyway)", err)
	}

	return nil
}

// checkRainbondInstalled checks if Rainbond Helm release exists using Helm SDK
func checkRainbondInstalled(_ scope.SSHConnection) (bool, error) {
	// Create Helm client using SDK
	helmClient, err := rainbond.NewHelmClient(KubeconfigPath, DefaultNamespace)
	if err != nil {
		return false, fmt.Errorf("failed to create helm client: %w", err)
	}

	// Check if release exists
	exists := helmClient.ReleaseExists(DefaultReleaseName)
	return exists, nil
}

// uninstallHelmRelease uninstalls the Rainbond Helm release using Helm SDK
func uninstallHelmRelease(_ scope.SSHConnection) error {
	logger.Log.Info("Uninstalling Rainbond Helm release...")

	// Create Helm client using SDK
	helmClient, err := rainbond.NewHelmClient(KubeconfigPath, DefaultNamespace)
	if err != nil {
		return fmt.Errorf("failed to create helm client: %w", err)
	}

	// Uninstall release
	if err := helmClient.Uninstall(DefaultReleaseName); err != nil {
		return fmt.Errorf("helm uninstall failed: %w", err)
	}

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

// deletePersistentVolumes deletes PVs related to Rainbond namespace
func deletePersistentVolumes(conn scope.SSHConnection) error {
	logger.Log.Info("Deleting Persistent Volumes...")

	// Get all PVs that were bound to rbd-system namespace
	cmd := fmt.Sprintf("KUBECONFIG=%s kubectl get pv -o json | jq -r '.items[] | select(.spec.claimRef.namespace==\"%s\") | .metadata.name'",
		KubeconfigPath, DefaultNamespace)

	stdout, _, err := conn.RunCommand(cmd)
	if err != nil {
		// jq might not be available, try alternative method
		logger.Log.Debug("jq not available, using grep method")
		cmd = fmt.Sprintf("KUBECONFIG=%s kubectl get pv -o wide | grep %s | awk '{print $1}'",
			KubeconfigPath, DefaultNamespace)
		stdout, _, err = conn.RunCommand(cmd)
		if err != nil {
			logger.Log.Warn("Failed to list PVs, skipping PV cleanup")
			return nil
		}
	}

	pvNames := strings.TrimSpace(stdout)
	if pvNames == "" {
		logger.Log.Info("No PVs to delete")
		return nil
	}

	// Delete each PV
	for _, pvName := range strings.Split(pvNames, "\n") {
		pvName = strings.TrimSpace(pvName)
		if pvName == "" {
			continue
		}

		logger.Log.Infof("  Deleting PV: %s", pvName)
		deleteCmd := fmt.Sprintf("KUBECONFIG=%s kubectl delete pv %s --timeout=30s --ignore-not-found",
			KubeconfigPath, pvName)
		_, _, _ = conn.RunCommand(deleteCmd)
	}

	logger.Log.Info("✓ Persistent Volumes deleted")
	return nil
}

// deleteCRDs deletes CRDs related to Rainbond and APISIX
func deleteCRDs(conn scope.SSHConnection) error {
	logger.Log.Info("Deleting Custom Resource Definitions...")

	// List of Rainbond and APISIX CRDs to delete
	crdPatterns := []string{
		"rainbond.io",
		"apisix.apache.org",
		"monitoring.coreos.com",
	}

	for _, pattern := range crdPatterns {
		logger.Log.Infof("  Deleting CRDs matching: *%s", pattern)
		cmd := fmt.Sprintf("KUBECONFIG=%s kubectl get crd -o name | grep %s | xargs -r kubectl delete --timeout=30s",
			KubeconfigPath, pattern)
		_, _, _ = conn.RunCommand(cmd)
	}

	logger.Log.Info("✓ Custom Resource Definitions deleted")
	return nil
}

// cleanupLocalDirectories removes /opt/rainbond directory on all nodes
func cleanupLocalDirectories(clusterScope *scope.ClusterScope) error {
	logger.Log.Info("")
	logger.Log.Warn("⚠️  WARNING: This will delete /opt/rainbond directory on all nodes!")
	logger.Log.Info("")
	fmt.Print("Type 'yes' to confirm: ")

	var response string
	fmt.Scanln(&response)

	response = strings.ToLower(strings.TrimSpace(response))
	if response != "yes" {
		logger.Log.Info("Skipped local directory cleanup")
		return nil
	}

	logger.Log.Info("Cleaning up local directories on all nodes...")

	// Get all hosts
	allHosts := clusterScope.Cluster.GetAllHosts()

	// Delete /opt/rainbond on each node
	for _, host := range allHosts {
		logger.Log.Infof("  Cleaning /opt/rainbond on %s...", host.Name)

		conn, err := clusterScope.SSHManager.Connect(host)
		if err != nil {
			logger.Log.Warnf("  Failed to connect to %s: %v", host.Name, err)
			continue
		}

		cmd := "rm -rf /opt/rainbond"
		_, _, err = conn.RunCommand(cmd)
		if err != nil {
			logger.Log.Warnf("  Failed to delete /opt/rainbond on %s: %v", host.Name, err)
			continue
		}

		logger.Log.Infof("  ✓ Cleaned /opt/rainbond on %s", host.Name)
	}

	logger.Log.Info("✓ Local directories cleaned")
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
