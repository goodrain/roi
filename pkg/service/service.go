package service

import (
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// Service is the base interface for all installation services
// Each service handles a specific aspect of the installation process
type Service interface {
	// Name returns the name of the service
	Name() string

	// PreCheck performs pre-installation checks
	PreCheck() error

	// Install performs the installation
	Install() error

	// PostCheck performs post-installation verification
	PostCheck() error
}

// StorageService handles storage configuration (LVM, NFS)
type StorageService interface {
	Service

	// ConfigureLVM configures LVM on the host
	ConfigureLVM() error

	// SetupNFSServer sets up NFS server
	SetupNFSServer() error

	// MountNFSClient mounts NFS share on client nodes
	MountNFSClient(serverIP, sharePath string) error

	// InstallNFSProvisioner installs NFS provisioner in Kubernetes
	InstallNFSProvisioner() error
}

// KubernetesService handles Kubernetes installation (RKE2)
type KubernetesService interface {
	Service

	// InstallRKE2 installs RKE2 on the host
	InstallRKE2() error

	// JoinCluster joins a node to the cluster
	JoinCluster(serverURL, token string) error

	// GetKubeconfig retrieves the kubeconfig file
	GetKubeconfig() (string, error)

	// WaitForReady waits for Kubernetes to be ready
	WaitForReady() error
}

// ComponentService handles component installation (Harbor, MySQL, Rainbond)
type ComponentService interface {
	Service

	// InstallHelm installs Helm
	InstallHelm() error

	// InstallHarbor installs Harbor via Helm (DEPRECATED)
	InstallHarbor() error

	// InstallHarborStandalone installs Harbor on dedicated nodes using Docker Compose
	InstallHarborStandalone() error

	// InstallMySQL installs MySQL cluster
	InstallMySQL() error

	// InstallRainbond installs Rainbond platform
	InstallRainbond() error
}

// NewStorageService creates a new storage service
func NewStorageService(machineScope *scope.MachineScope) StorageService {
	return &StorageServiceImpl{
		machineScope: machineScope,
	}
}

// NewKubernetesService creates a new Kubernetes service
func NewKubernetesService(machineScope *scope.MachineScope) KubernetesService {
	return &KubernetesServiceImpl{
		machineScope: machineScope,
	}
}

// NewComponentService creates a new component service
func NewComponentService(clusterScope *scope.ClusterScope) ComponentService {
	return &ComponentServiceImpl{
		clusterScope: clusterScope,
	}
}
