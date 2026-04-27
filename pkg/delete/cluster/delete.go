package cluster

import (
	"fmt"
	"strings"
	"sync"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/delete/node"
	"github.com/rainbond/rainbond-offline-installer/pkg/delete/rainbond"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// DeleteCluster deletes the entire RKE2 cluster
func DeleteCluster(clusterScope *scope.ClusterScope) error {
	cluster := clusterScope.Cluster

	// Step 1: Uninstall Rainbond if installed
	logger.Log.Info("[1/3] Uninstalling Rainbond")
	logger.Log.Info(strings.Repeat("-", 50))
	if err := rainbond.UninstallRainbond(clusterScope, true); err != nil {
		logger.Log.Warnf("Failed to uninstall Rainbond: %v (continuing anyway)", err)
	}
	logger.Log.Success("Phase completed\n")

	// Step 2: Get all hosts
	allHosts := cluster.GetAllHosts()
	if len(allHosts) == 0 {
		return fmt.Errorf("no hosts found in cluster configuration")
	}

	// Step 3: Stop RKE2 services on all nodes (in parallel)
	logger.Log.Info("[2/3] Stopping RKE2 Services")
	logger.Log.Info(strings.Repeat("-", 50))
	logger.Log.Infof("Found %d nodes to process\n", len(allHosts))
	if err := stopAllRKE2Services(clusterScope, allHosts); err != nil {
		logger.Log.Warnf("Some services failed to stop: %v (continuing anyway)", err)
	}
	logger.Log.Success("Phase completed\n")

	// Step 4: Uninstall RKE2 from all nodes (in parallel)
	logger.Log.Info("[3/3] Uninstalling RKE2")
	logger.Log.Info(strings.Repeat("-", 50))
	if err := uninstallAllNodes(clusterScope, allHosts); err != nil {
		logger.Log.Warnf("Some nodes failed to uninstall: %v (continuing anyway)", err)
	}
	logger.Log.Success("Phase completed\n")

	// Step 5: Cleanup temporary artifacts directory
	logger.Log.Info("Cleaning up temporary artifacts")
	logger.Log.Info(strings.Repeat("-", 50))
	if err := cleanupArtifactsDir(clusterScope, allHosts); err != nil {
		logger.Log.Warnf("Failed to cleanup artifacts: %v (continuing anyway)", err)
	}
	logger.Log.Success("Cleanup completed")

	return nil
}

// stopAllRKE2Services stops RKE2 services on all nodes in parallel
func stopAllRKE2Services(clusterScope *scope.ClusterScope, hosts []*v1alpha1.HostConfig) error {
	var wg sync.WaitGroup
	errors := make(chan error, len(hosts))

	for _, host := range hosts {
		wg.Add(1)
		go func(h *v1alpha1.HostConfig) {
			defer wg.Done()

			logger.Log.Step("Stopping RKE2 on %s...", h.Name)

			conn, err := clusterScope.SSHManager.Connect(h)
			if err != nil {
				logger.Log.Warnf("  Failed to connect to %s: %v", h.Name, err)
				errors <- fmt.Errorf("failed to connect to %s: %w", h.Name, err)
				return
			}

			if err := node.StopRKE2Service(conn, h.Name); err != nil {
				logger.Log.Warnf("  Failed to stop RKE2 on %s: %v", h.Name, err)
				errors <- fmt.Errorf("failed to stop RKE2 on %s: %w", h.Name, err)
				return
			}

			logger.Log.SubStep("✓ Stopped RKE2 on %s", h.Name)
		}(host)
	}

	wg.Wait()
	close(errors)

	// Collect any errors
	var errs []error
	for err := range errors {
		errs = append(errs, err)
	}

	if len(errs) > 0 {
		return fmt.Errorf("encountered %d errors while stopping services", len(errs))
	}

	return nil
}

// uninstallAllNodes uninstalls RKE2 from all nodes in parallel
func uninstallAllNodes(clusterScope *scope.ClusterScope, hosts []*v1alpha1.HostConfig) error {
	cluster := clusterScope.Cluster
	var wg sync.WaitGroup
	errors := make(chan error, len(hosts))

	for _, host := range hosts {
		wg.Add(1)
		go func(h *v1alpha1.HostConfig) {
			defer wg.Done()

			logger.Log.Step("Uninstalling RKE2 on %s...", h.Name)

			conn, err := clusterScope.SSHManager.Connect(h)
			if err != nil {
				logger.Log.Warnf("  Failed to connect to %s: %v", h.Name, err)
				errors <- fmt.Errorf("failed to connect to %s: %w", h.Name, err)
				return
			}

			// Determine node type
			nodeType := node.GetNodeType(cluster, h.Name)

			if err := node.UninstallRKE2(conn, h.Name, nodeType); err != nil {
				logger.Log.Warnf("  Failed to uninstall RKE2 on %s: %v", h.Name, err)
				errors <- fmt.Errorf("failed to uninstall RKE2 on %s: %w", h.Name, err)
				return
			}

			logger.Log.SubStep("✓ Uninstalled RKE2 on %s", h.Name)
		}(host)
	}

	wg.Wait()
	close(errors)

	// Collect any errors
	var errs []error
	for err := range errors {
		errs = append(errs, err)
	}

	if len(errs) > 0 {
		return fmt.Errorf("encountered %d errors while uninstalling", len(errs))
	}

	return nil
}

// cleanupArtifactsDir removes /tmp/rke2-artifacts directory from all nodes
func cleanupArtifactsDir(clusterScope *scope.ClusterScope, hosts []*v1alpha1.HostConfig) error {
	var wg sync.WaitGroup
	errors := make(chan error, len(hosts))
	artifactsDir := "/tmp/rke2-artifacts"

	for _, host := range hosts {
		wg.Add(1)
		go func(h *v1alpha1.HostConfig) {
			defer wg.Done()

			logger.Log.Step("Cleaning artifacts on %s...", h.Name)

			conn, err := clusterScope.SSHManager.Connect(h)
			if err != nil {
				logger.Log.Warnf("  Failed to connect to %s: %v", h.Name, err)
				errors <- fmt.Errorf("failed to connect to %s: %w", h.Name, err)
				return
			}

			// Remove artifacts directory
			cmd := fmt.Sprintf("rm -rf %s", artifactsDir)
			if _, _, err := conn.RunCommand(cmd); err != nil {
				logger.Log.Warnf("  Failed to cleanup artifacts on %s: %v", h.Name, err)
				errors <- fmt.Errorf("failed to cleanup artifacts on %s: %w", h.Name, err)
				return
			}

			logger.Log.SubStep("✓ Cleaned artifacts on %s", h.Name)
		}(host)
	}

	wg.Wait()
	close(errors)

	// Collect any errors
	var errs []error
	for err := range errors {
		errs = append(errs, err)
	}

	if len(errs) > 0 {
		return fmt.Errorf("encountered %d errors while cleaning artifacts", len(errs))
	}

	return nil
}
