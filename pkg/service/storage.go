package service

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/internal/lvm"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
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
	// TODO: Check if required tools are available (lvm2, nfs-utils, etc.)
	return nil
}

// Install performs the installation
func (s *StorageServiceImpl) Install() error {
	// Determine what to install based on configuration
	cluster := s.machineScope.ClusterScope.Cluster

	// Configure LVM if this host has LVM configuration
	if cluster.Storage.LVM.Enabled {
		lvmConfig := cluster.GetLVMConfig(s.machineScope.Host.Name)
		if lvmConfig != nil {
			if err := s.ConfigureLVM(); err != nil {
				return err
			}
		}
	}

	// Setup NFS server if this is the NFS server node
	if s.machineScope.HasRole("nfs-server") {
		if err := s.SetupNFSServer(); err != nil {
			return err
		}
	}

	return nil
}

// PostCheck performs post-installation verification
func (s *StorageServiceImpl) PostCheck() error {
	// TODO: Verify LVM and NFS are configured correctly
	return nil
}

// ConfigureLVM configures LVM on the host using new modular LVM implementation
func (s *StorageServiceImpl) ConfigureLVM() error {
	cluster := s.machineScope.ClusterScope.Cluster

	// Get LVM configuration for this host
	nodeLVMConfig := cluster.GetLVMConfig(s.machineScope.Host.Name)
	if nodeLVMConfig == nil {
		logger.Log.Debugf("No LVM configuration found for host %s", s.machineScope.Host.Name)
		return nil
	}

	// Create LVM service
	lvmService := lvm.NewService(cluster, s.machineScope.ClusterScope.SSHManager)

	// Find the configuration for current host
	configs := lvmService.GetConfigs()
	var currentConfig *lvm.HostLVMConfig
	for i := range configs {
		if configs[i].Host.Name == s.machineScope.Host.Name {
			currentConfig = &configs[i]
			break
		}
	}

	if currentConfig == nil {
		return fmt.Errorf("LVM configuration not found for host %s", s.machineScope.Host.Name)
	}

	// Create LVM using new executor
	executor := lvm.NewExecutor(s.machineScope.ClusterScope.SSHManager)
	if err := executor.CreateLVM(currentConfig); err != nil {
		return fmt.Errorf("failed to configure LVM: %w", err)
	}

	logger.Log.Infof("✓ LVM configured successfully on %s", s.machineScope.Host.Name)
	return nil
}

// SetupNFSServer sets up NFS server
func (s *StorageServiceImpl) SetupNFSServer() error {
	conn := s.machineScope.Connection
	cluster := s.machineScope.ClusterScope.Cluster

	sharePath := cluster.Storage.NFS.SharePath
	if sharePath == "" {
		sharePath = "/share/kubernetes"
	}

	fmt.Printf("    - Installing NFS server...\n")

	// Install NFS server
	script := `
# Install NFS server
yum install -y nfs-utils rpcbind 2>/dev/null || apt-get install -y nfs-kernel-server rpcbind 2>/dev/null

# Start and enable services
systemctl start rpcbind
systemctl enable rpcbind
systemctl start nfs-server 2>/dev/null || systemctl start nfs-kernel-server 2>/dev/null
systemctl enable nfs-server 2>/dev/null || systemctl enable nfs-kernel-server 2>/dev/null
`
	_, stderr, err := conn.RunScript(script)
	if err != nil {
		return fmt.Errorf("failed to install NFS server (stderr: %s): %w", stderr, err)
	}

	// Create share directory
	fmt.Printf("    - Configuring NFS share %s...\n", sharePath)
	_, stderr, err = conn.RunCommand(fmt.Sprintf("mkdir -p %s && chmod 777 %s", sharePath, sharePath))
	if err != nil {
		return fmt.Errorf("failed to create share directory (stderr: %s): %w", stderr, err)
	}

	// Configure exports
	exportEntry := fmt.Sprintf("%s *(rw,sync,no_root_squash,no_subtree_check)", sharePath)
	script = fmt.Sprintf(`
grep -q "%s" /etc/exports || echo "%s" >> /etc/exports
exportfs -ra
`, sharePath, exportEntry)
	_, stderr, err = conn.RunScript(script)
	if err != nil {
		return fmt.Errorf("failed to configure NFS exports (stderr: %s): %w", stderr, err)
	}

	fmt.Printf("      ✓ NFS share configured\n")

	return nil
}

// MountNFSClient mounts NFS share on client nodes
func (s *StorageServiceImpl) MountNFSClient(serverIP, sharePath string) error {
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
	cluster := s.machineScope.ClusterScope.Cluster
	conn := s.machineScope.Connection

	fmt.Println("    - Installing NFS provisioner...")

	// Get NFS server configuration
	nfsServerIP := cluster.GetNFSServerIP()
	if nfsServerIP == "" {
		return fmt.Errorf("NFS server IP not found")
	}

	sharePath := cluster.Storage.NFS.SharePath
	if sharePath == "" {
		sharePath = "/share/kubernetes"
	}

	storageClassName := cluster.Storage.NFS.StorageClass.Name
	if storageClassName == "" {
		storageClassName = "nfs-storage"
	}

	// Check if Helm is available
	_, _, err := conn.RunCommand("helm version")
	if err != nil {
		return fmt.Errorf("helm is not available, install Helm first")
	}

	// Add NFS provisioner Helm repository
	conn.RunCommand("helm repo add nfs-subdir-external-provisioner https://kubernetes-sigs.github.io/nfs-subdir-external-provisioner/")
	conn.RunCommand("helm repo update")

	// Create namespace
	namespace := "nfs-provisioner"
	conn.RunCommand(fmt.Sprintf("kubectl create namespace %s 2>/dev/null || true", namespace))

	// Prepare values
	values := fmt.Sprintf(`
nfs:
  server: %s
  path: %s

storageClass:
  name: %s
  defaultClass: %t
  reclaimPolicy: %s
  archiveOnDelete: %t
`,
		nfsServerIP,
		sharePath,
		storageClassName,
		cluster.Storage.NFS.StorageClass.IsDefault,
		cluster.Storage.NFS.StorageClass.ReclaimPolicy,
		cluster.Storage.NFS.StorageClass.ArchiveOnDelete,
	)

	// Write values to file
	valuesPath := "/tmp/nfs-provisioner-values.yaml"
	if err := conn.(*scope.SSHConnectionImpl).WriteFile(valuesPath, values, 0644); err != nil {
		return fmt.Errorf("failed to write NFS provisioner values: %w", err)
	}

	// Install NFS provisioner
	installCmd := fmt.Sprintf(
		"helm upgrade --install nfs-provisioner nfs-subdir-external-provisioner/nfs-subdir-external-provisioner "+
			"--namespace %s "+
			"--values %s "+
			"--wait "+
			"--timeout 10m",
		namespace,
		valuesPath,
	)

	_, stderr, err := conn.RunCommand(installCmd)
	if err != nil {
		return fmt.Errorf("failed to install NFS provisioner (stderr: %s): %w", stderr, err)
	}

	fmt.Printf("      ✓ NFS provisioner installed (StorageClass: %s)\n", storageClassName)

	// Cleanup
	conn.RunCommand(fmt.Sprintf("rm -f %s", valuesPath))

	return nil
}
