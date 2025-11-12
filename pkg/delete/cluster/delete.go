package cluster

import (
	"fmt"
	"sync"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/delete/node"
	"github.com/rainbond/rainbond-offline-installer/pkg/delete/rainbond"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// DeleteCluster deletes the entire RKE2 cluster
// force: if true, completely removes all data including etcd
func DeleteCluster(clusterScope *scope.ClusterScope, force bool) error {
	cluster := clusterScope.Cluster

	logger.Log.Info("=== Starting Cluster Deletion ===")

	// Step 1: Uninstall Rainbond if installed
	logger.Log.Info("Step 1: Checking for Rainbond installation...")
	if err := rainbond.UninstallRainbond(clusterScope, true); err != nil {
		logger.Log.Warnf("Failed to uninstall Rainbond: %v (continuing anyway)", err)
	}

	// Step 2: Get all hosts
	allHosts := cluster.GetAllHosts()
	if len(allHosts) == 0 {
		return fmt.Errorf("no hosts found in cluster configuration")
	}

	logger.Log.Infof("Found %d nodes to clean", len(allHosts))

	// Step 3: Stop RKE2 services on all nodes (in parallel)
	logger.Log.Info("Step 2: Stopping RKE2 services on all nodes...")
	if err := stopAllRKE2Services(clusterScope, allHosts); err != nil {
		logger.Log.Warnf("Some services failed to stop: %v (continuing anyway)", err)
	}

	// Step 4: Uninstall RKE2 from all nodes (in parallel)
	logger.Log.Info("Step 3: Uninstalling RKE2 from all nodes...")
	if err := uninstallAllNodes(clusterScope, allHosts); err != nil {
		logger.Log.Warnf("Some nodes failed to uninstall: %v (continuing anyway)", err)
	}

	// Step 5: Clean up system on all nodes (in parallel)
	logger.Log.Info("Step 4: Cleaning up system on all nodes...")
	if err := cleanupAllNodes(clusterScope, allHosts); err != nil {
		logger.Log.Warnf("Some nodes failed to cleanup: %v (continuing anyway)", err)
	}

	logger.Log.Success("✓ Cluster deletion completed")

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

			logger.Log.Infof("  Stopping RKE2 on %s...", h.Name)

			conn, err := clusterScope.SSHManager.Connect(h)
			if err != nil {
				logger.Log.Warnf("  Failed to connect to %s: %v", h.Name, err)
				errors <- fmt.Errorf("failed to connect to %s: %w", h.Name, err)
				return
			}

			if err := node.StopRKE2Service(conn); err != nil {
				logger.Log.Warnf("  Failed to stop RKE2 on %s: %v", h.Name, err)
				errors <- fmt.Errorf("failed to stop RKE2 on %s: %w", h.Name, err)
				return
			}

			logger.Log.Infof("  ✓ Stopped RKE2 on %s", h.Name)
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

			logger.Log.Infof("  Uninstalling RKE2 on %s...", h.Name)

			conn, err := clusterScope.SSHManager.Connect(h)
			if err != nil {
				logger.Log.Warnf("  Failed to connect to %s: %v", h.Name, err)
				errors <- fmt.Errorf("failed to connect to %s: %w", h.Name, err)
				return
			}

			// Determine node type
			nodeType := node.GetNodeType(cluster, h.Name)

			if err := node.UninstallRKE2(conn, nodeType); err != nil {
				logger.Log.Warnf("  Failed to uninstall RKE2 on %s: %v", h.Name, err)
				errors <- fmt.Errorf("failed to uninstall RKE2 on %s: %w", h.Name, err)
				return
			}

			logger.Log.Infof("  ✓ Uninstalled RKE2 on %s", h.Name)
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

// cleanupAllNodes cleans up system on all nodes in parallel
func cleanupAllNodes(clusterScope *scope.ClusterScope, hosts []*v1alpha1.HostConfig) error {
	var wg sync.WaitGroup
	errors := make(chan error, len(hosts))

	for _, host := range hosts {
		wg.Add(1)
		go func(h *v1alpha1.HostConfig) {
			defer wg.Done()

			logger.Log.Infof("  Cleaning up %s...", h.Name)

			conn, err := clusterScope.SSHManager.Connect(h)
			if err != nil {
				logger.Log.Warnf("  Failed to connect to %s: %v", h.Name, err)
				errors <- fmt.Errorf("failed to connect to %s: %w", h.Name, err)
				return
			}

			if err := node.CleanupSystem(conn); err != nil {
				logger.Log.Warnf("  Failed to cleanup %s: %v", h.Name, err)
				errors <- fmt.Errorf("failed to cleanup %s: %w", h.Name, err)
				return
			}

			logger.Log.Infof("  ✓ Cleaned up %s", h.Name)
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
		return fmt.Errorf("encountered %d errors while cleaning up", len(errs))
	}

	return nil
}
