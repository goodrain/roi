package addnode

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/internal/optimize"
	"github.com/rainbond/rainbond-offline-installer/internal/storage/nfs"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// PrepareSystemDependencies prepares system dependencies for new nodes
func PrepareSystemDependencies(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
	// cluster := clusterScope.Cluster

	// TODO: automatic dependency installation is disabled for now
	// Users need to manually install NFS client dependencies when required.
	// Uncomment below when automatic installation is ready

	// Check if cluster uses NFS storage
	// if cluster.Storage.NFS.Enabled {
	// 	logger.Log.Info("Installing NFS client on new nodes...")
	// 	if err := installNFSClient(clusterScope, nodes); err != nil {
	// 		logger.Log.Warnf("Failed to install NFS client: %v (continuing anyway)", err)
	// 	}
	// }

	logger.Log.Info("System dependency preparation skipped (automatic install disabled)")
	logger.Log.Info("Please ensure the following packages are manually installed if needed:")
	logger.Log.Info("  - For NFS: nfs-utils (CentOS) or nfs-common (Ubuntu), rpcbind")

	// Add more dependencies here if needed
	// - Container runtime prerequisites
	// - Network plugins prerequisites
	// - Other cluster-specific dependencies

	return nil
}

// installNFSClient installs NFS client packages on nodes
func installNFSClient(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
	cluster := clusterScope.Cluster
	nfsService := nfs.NewService(cluster, clusterScope.SSHManager, "")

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

	// 4. Configure AppArmor unconfined restriction for bundled RKE2 on high Ubuntu kernels.
	// Uses the same strict inspect/apply/verify pipeline as initial prepare; failure blocks node join.
	if clusterScope.Cluster == nil || optimize.ShouldManageAppArmorForHost(clusterScope.Cluster, host.Name) {
		targetK8s := ""
		if clusterScope.Cluster != nil {
			targetK8s = clusterScope.Cluster.Kubernetes.Version
		}
		msg, skipped, err := optimize.EnsureAppArmorForRKE2Node(conn, host.Name, targetK8s)
		if err != nil {
			return fmt.Errorf("AppArmor compatibility check failed on %s: %w", host.Name, err)
		}
		if skipped {
			logger.Log.Debugf("  AppArmor check on %s: %s", host.Name, msg)
		} else {
			logger.Log.Infof("  ✓ AppArmor compatibility on %s: %s", host.Name, msg)
		}
	}

	logger.Log.Infof("✓ Node %s system prepared", host.Name)
	return nil
}

// inspectAddNodeAppArmor probes new Kubernetes-managed nodes before confirmation
// so administrators are informed of any host AppArmor sysctl changes upfront.
func inspectAddNodeAppArmor(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) ([]string, error) {
	if clusterScope == nil || clusterScope.SSHManager == nil {
		return nil, nil
	}
	targetK8s := ""
	if clusterScope.Cluster != nil {
		targetK8s = clusterScope.Cluster.Kubernetes.Version
	}
	var affected []string
	for _, host := range nodes {
		if host == nil {
			continue
		}
		if clusterScope.Cluster != nil && !optimize.ShouldManageAppArmorForHost(clusterScope.Cluster, host.Name) {
			continue
		}
		conn, err := clusterScope.SSHManager.Connect(host)
		if err != nil {
			return nil, fmt.Errorf("failed to connect to %s for AppArmor compatibility inspection: %w", host.Name, err)
		}
		status, err := optimize.InspectAppArmorHost(conn)
		if err != nil {
			return nil, fmt.Errorf("failed to inspect AppArmor state on %s: %w", host.Name, err)
		}
		if status.ApplicableForInitialCheck(targetK8s) && status.Knob == "1" {
			affected = append(affected, host.Name)
		}
	}
	return affected, nil
}
