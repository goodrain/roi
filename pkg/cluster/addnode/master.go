package addnode

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/internal/rke2"
	"github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// installMasterNode installs RKE2 server on a master node
func installMasterNode(clusterScope *scope.ClusterScope, host *v1alpha1.HostConfig, clusterStatus *status.ClusterStatus, packageMode string) error {
	cluster := clusterScope.Cluster

	conn, err := clusterScope.SSHManager.Connect(host)
	if err != nil {
		return fmt.Errorf("failed to connect: %w", err)
	}

	// Create RKE2 service
	rke2Service := rke2.NewService(cluster, packageMode, clusterScopeMultiArch(clusterScope))

	// Server URL for joining existing cluster
	serverURL := clusterStatus.APIServerEndpoint

	logger.Log.Infof("  Installing RKE2 server on %s...", host.Name)
	logger.Log.Infof("  Joining existing cluster at %s", serverURL)

	// Install additional server (joining existing cluster)
	if err := rke2Service.InstallAdditionalServer(conn, host, serverURL); err != nil {
		return fmt.Errorf("failed to install server: %w", err)
	}

	// Wait for this server node to join the cluster
	logger.Log.Infof("  Waiting for server %s to join cluster...", host.Name)
	if err := waitForSingleNodeReady(clusterScope, host, clusterStatus); err != nil {
		return fmt.Errorf("server failed to join cluster: %w", err)
	}

	logger.Log.Success("✓ RKE2 server installed on %s", host.Name)
	return nil
}

// installEtcdNode installs RKE2 server with etcd-only role
func installEtcdNode(clusterScope *scope.ClusterScope, host *v1alpha1.HostConfig, clusterStatus *status.ClusterStatus, packageMode string) error {
	cluster := clusterScope.Cluster

	conn, err := clusterScope.SSHManager.Connect(host)
	if err != nil {
		return fmt.Errorf("failed to connect: %w", err)
	}

	// Create RKE2 service
	rke2Service := rke2.NewService(cluster, packageMode, clusterScopeMultiArch(clusterScope))

	// Server URL for joining existing cluster
	serverURL := clusterStatus.APIServerEndpoint

	logger.Log.Infof("  Installing RKE2 etcd on %s...", host.Name)
	logger.Log.Infof("  Joining existing etcd cluster at %s", serverURL)

	// For etcd-only nodes, we still use InstallAdditionalServer
	// The role configuration will be handled by RKE2 service based on cluster config
	if err := rke2Service.InstallAdditionalServer(conn, host, serverURL); err != nil {
		return fmt.Errorf("failed to install etcd: %w", err)
	}

	// Wait for this etcd node to join
	logger.Log.Infof("  Waiting for etcd node %s to join cluster...", host.Name)
	if err := waitForSingleNodeReady(clusterScope, host, clusterStatus); err != nil {
		return fmt.Errorf("etcd node failed to join cluster: %w", err)
	}

	logger.Log.Success("✓ RKE2 etcd installed on %s", host.Name)
	return nil
}

// waitForSingleNodeReady waits for a single node to become ready
func waitForSingleNodeReady(clusterScope *scope.ClusterScope, node *v1alpha1.HostConfig, clusterStatus *status.ClusterStatus) error {
	nodes := []*v1alpha1.HostConfig{node}
	return waitForNodesReady(clusterScope, nodes, clusterStatus)
}
