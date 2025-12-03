package addnode

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/internal/storage/nfs"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// PrepareSystemDependencies prepares system dependencies for new nodes
func PrepareSystemDependencies(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
	// cluster := clusterScope.Cluster

	// TODO: NFS/LVM automatic installation is disabled for now
	// Users need to manually install nfs-utils, rpcbind, lvm2, xfsprogs
	// Uncomment below when automatic installation is ready

	// Check if cluster uses NFS storage
	// if cluster.Storage.NFS.Enabled {
	// 	logger.Log.Info("Installing NFS client on new nodes...")
	// 	if err := installNFSClient(clusterScope, nodes); err != nil {
	// 		logger.Log.Warnf("Failed to install NFS client: %v (continuing anyway)", err)
	// 	}
	// }

	logger.Log.Info("System dependency preparation skipped (NFS/LVM auto-install disabled)")
	logger.Log.Info("Please ensure the following packages are manually installed if needed:")
	logger.Log.Info("  - For NFS: nfs-utils (CentOS) or nfs-common (Ubuntu), rpcbind")
	logger.Log.Info("  - For LVM: lvm2, xfsprogs")

	// Add more dependencies here if needed
	// - Container runtime prerequisites
	// - Network plugins prerequisites
	// - Other cluster-specific dependencies

	return nil
}

// installNFSClient installs NFS client packages on nodes
func installNFSClient(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
	cluster := clusterScope.Cluster
	nfsService := nfs.NewService(cluster, clusterScope.SSHManager)

	for _, host := range nodes {
		logger.Log.Infof("  Installing NFS client on %s...", host.Name)

		conn, err := clusterScope.SSHManager.Connect(host)
		if err != nil {
			logger.Log.Warnf("  Failed to connect to %s: %v", host.Name, err)
			continue
		}

		if err := nfsService.InstallClient(conn); err != nil {
			logger.Log.Warnf("  Failed to install NFS client on %s: %v", host.Name, err)
			continue
		}

		logger.Log.Infof("  ✓ NFS client installed on %s", host.Name)
	}

	logger.Log.Info("✓ NFS client installation completed")
	return nil
}

// PrepareNodeSystem prepares a single node's system configuration
func PrepareNodeSystem(clusterScope *scope.ClusterScope, host *v1alpha1.HostConfig) error {
	logger.Log.Infof("Preparing system on node: %s", host.Name)

	conn, err := clusterScope.SSHManager.Connect(host)
	if err != nil {
		return fmt.Errorf("failed to connect to %s: %w", host.Name, err)
	}

	// 1. Check if RKE2 is already installed
	stdout, _, _ := conn.RunCommand("command -v rke2")
	if stdout != "" {
		logger.Log.Warnf("  RKE2 already installed on %s, will reconfigure", host.Name)
	}

	// 2. Check system requirements (could add more checks here)
	// - Memory
	// - Disk space
	// - Network connectivity

	// 3. Disable swap if enabled (Kubernetes requirement)
	logger.Log.Debugf("  Disabling swap on %s...", host.Name)
	conn.RunCommand("swapoff -a")
	conn.RunCommand("sed -i '/swap/d' /etc/fstab")

	// 4. Configure kernel modules and sysctl (if needed)
	// This is typically done by RKE2 installer, but we can pre-configure

	logger.Log.Infof("✓ Node %s system prepared", host.Name)
	return nil
}
