package service

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/internal/storage/nfs"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// StorageServiceImpl implements StorageService
type StorageServiceImpl struct {
	machineScope *scope.MachineScope
}

// Name returns the service name
func (s *StorageServiceImpl) Name() string {
	return "StorageService"
}

// PreCheck performs pre-installation checks
func (s *StorageServiceImpl) PreCheck() error {
	cluster := s.machineScope.ClusterScope.Cluster
	conn := s.machineScope.Connection

	// Check NFS server requirements if this node is NFS server
	if s.machineScope.HasRole("nfs-server") && cluster.Storage.NFS.Enabled {
		nfsService := nfs.NewService(cluster, s.machineScope.ClusterScope.SSHManager, s.machineScope.ClusterScope.Options.PackageMode)
		if err := nfsService.PreCheckServer(conn); err != nil {
			return fmt.Errorf("NFS server pre-check failed: %w", err)
		}
	}

	return nil
}

// Install performs the installation
func (s *StorageServiceImpl) Install() error {
	// Determine what to install based on configuration
	cluster := s.machineScope.ClusterScope.Cluster

	// Setup NFS server if this is the NFS server node
	if s.machineScope.HasRole("nfs-server") {
		nfsService := nfs.NewService(cluster, s.machineScope.ClusterScope.SSHManager, s.machineScope.ClusterScope.Options.PackageMode)
		if err := nfsService.InstallServer(s.machineScope.Connection); err != nil {
			return err
		}
	}

	return nil
}

// PostCheck performs post-installation verification
func (s *StorageServiceImpl) PostCheck() error {
	cluster := s.machineScope.ClusterScope.Cluster
	conn := s.machineScope.Connection

	// Verify NFS server if this node is NFS server
	if s.machineScope.HasRole("nfs-server") && cluster.Storage.NFS.Enabled {
		nfsService := nfs.NewService(cluster, s.machineScope.ClusterScope.SSHManager, s.machineScope.ClusterScope.Options.PackageMode)
		if err := nfsService.PostCheckServer(conn); err != nil {
			return fmt.Errorf("NFS server post-check failed: %w", err)
		}
	}

	return nil
}

// SetupNFSServer sets up NFS server
func (s *StorageServiceImpl) SetupNFSServer() error {
	// Note: Package installation is disabled in nfs.InstallServer()
	// Users need to manually install nfs-utils/nfs-kernel-server, rpcbind
	// But the service configuration (starting services, creating directories, configuring exports) will proceed
	nfsService := nfs.NewService(s.machineScope.ClusterScope.Cluster, s.machineScope.ClusterScope.SSHManager, s.machineScope.ClusterScope.Options.PackageMode)
	return nfsService.InstallServer(s.machineScope.Connection)
}

// MountNFSClient mounts NFS share on client nodes
func (s *StorageServiceImpl) MountNFSClient(serverIP, sharePath string) error {
	// This functionality could be moved to nfs module if needed
	// For now, keep the simple implementation here
	conn := s.machineScope.Connection

	// Install NFS client
	conn.RunCommand("yum install -y nfs-utils || apt-get install -y nfs-common")

	// Create mount point
	mountPoint := sharePath
	conn.RunCommand(fmt.Sprintf("mkdir -p %s", mountPoint))

	// Mount NFS share
	_, stderr, err := conn.RunCommand(fmt.Sprintf("mount -t nfs %s:%s %s", serverIP, sharePath, mountPoint))
	if err != nil {
		return fmt.Errorf("failed to mount NFS share (stderr: %s): %w", stderr, err)
	}

	// Add to fstab
	fstabEntry := fmt.Sprintf("%s:%s %s nfs defaults 0 0", serverIP, sharePath, mountPoint)
	script := fmt.Sprintf(`
grep -q "%s:%s" /etc/fstab || echo "%s" >> /etc/fstab
`, serverIP, sharePath, fstabEntry)
	conn.RunScript(script)

	return nil
}

// InstallNFSProvisioner installs NFS provisioner in Kubernetes
func (s *StorageServiceImpl) InstallNFSProvisioner() error {
	nfsService := nfs.NewService(s.machineScope.ClusterScope.Cluster, s.machineScope.ClusterScope.SSHManager, s.machineScope.ClusterScope.Options.PackageMode)
	return nfsService.InstallProvisioner(s.machineScope.Connection)
}
