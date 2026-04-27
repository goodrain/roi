package addnode

import (
	"fmt"
	"sync"

	"github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// NodeInstallResult represents the result of installing RKE2 on a node
type NodeInstallResult struct {
	Node  *v1alpha1.HostConfig
	Error error
}

// InstallRKE2Concurrently installs RKE2 on multiple nodes concurrently
// Note: Master nodes should still be added sequentially to avoid etcd issues
func InstallRKE2Concurrently(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *status.ClusterStatus) error {
	cluster := clusterScope.Cluster

	// Separate nodes by type
	var masterNodes []*v1alpha1.HostConfig
	var workerNodes []*v1alpha1.HostConfig

	for _, node := range nodes {
		roles := cluster.GetHostRoles(node.Name)
		isMasterOrEtcd := false

		for _, role := range roles {
			if role == "master" || role == "etcd" {
				isMasterOrEtcd = true
				break
			}
		}

		if isMasterOrEtcd {
			masterNodes = append(masterNodes, node)
		} else {
			workerNodes = append(workerNodes, node)
		}
	}

	// Install master nodes sequentially (to avoid etcd race conditions)
	if len(masterNodes) > 0 {
		logger.Log.Infof("Installing %d master/etcd nodes sequentially...", len(masterNodes))
		for _, node := range masterNodes {
			if err := installRKE2OnNode(clusterScope, node, clusterStatus, ""); err != nil {
				return fmt.Errorf("failed to install RKE2 on master %s: %w", node.Name, err)
			}
		}
		logger.Log.Success("✓ All master/etcd nodes installed")
	}

	// Install worker nodes concurrently
	if len(workerNodes) > 0 {
		logger.Log.Infof("Installing %d worker nodes concurrently...", len(workerNodes))
		if err := installWorkersConcurrently(clusterScope, workerNodes, clusterStatus); err != nil {
			return err
		}
		logger.Log.Success("✓ All worker nodes installed")
	}

	return nil
}

// installWorkersConcurrently installs RKE2 agent on multiple worker nodes concurrently
func installWorkersConcurrently(clusterScope *scope.ClusterScope, workers []*v1alpha1.HostConfig, clusterStatus *status.ClusterStatus) error {
	var wg sync.WaitGroup
	results := make(chan NodeInstallResult, len(workers))

	// Install workers concurrently
	for _, worker := range workers {
		wg.Add(1)
		go func(node *v1alpha1.HostConfig) {
			defer wg.Done()

			logger.Log.Infof("  [Concurrent] Installing on %s...", node.Name)
			err := installRKE2OnNode(clusterScope, node, clusterStatus, "")

			results <- NodeInstallResult{
				Node:  node,
				Error: err,
			}
		}(worker)
	}

	// Wait for all installations to complete
	wg.Wait()
	close(results)

	// Check results
	var errors []error
	successCount := 0

	for result := range results {
		if result.Error != nil {
			logger.Log.Errorf("  ✗ Failed to install on %s: %v", result.Node.Name, result.Error)
			errors = append(errors, fmt.Errorf("%s: %w", result.Node.Name, result.Error))
		} else {
			logger.Log.Infof("  ✓ Installed on %s", result.Node.Name)
			successCount++
		}
	}

	if len(errors) > 0 {
		logger.Log.Warnf("Completed with %d successes and %d failures", successCount, len(errors))
		return fmt.Errorf("failed to install on %d nodes", len(errors))
	}

	return nil
}

// PrepareNodesConcurrently prepares multiple nodes concurrently
func PrepareNodesConcurrently(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
	var wg sync.WaitGroup
	errors := make(chan error, len(nodes))

	for _, node := range nodes {
		wg.Add(1)
		go func(n *v1alpha1.HostConfig) {
			defer wg.Done()

			logger.Log.Infof("  [Concurrent] Preparing %s...", n.Name)
			if err := PrepareNodeSystem(clusterScope, n); err != nil {
				logger.Log.Errorf("  ✗ Failed to prepare %s: %v", n.Name, err)
				errors <- fmt.Errorf("%s: %w", n.Name, err)
			} else {
				logger.Log.Infof("  ✓ Prepared %s", n.Name)
			}
		}(node)
	}

	wg.Wait()
	close(errors)

	// Collect errors
	var errs []error
	for err := range errors {
		errs = append(errs, err)
	}

	if len(errs) > 0 {
		return fmt.Errorf("failed to prepare %d nodes", len(errs))
	}

	return nil
}
