package nfs

import (
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// Service handles NFS operations
type Service struct {
	cluster     *v1alpha1.Cluster
	sshManager  scope.SSHManager
	config      *Config
	packageMode string
}

// NewService creates a new NFS service
func NewService(cluster *v1alpha1.Cluster, sshManager scope.SSHManager, packageMode string) *Service {
	config := &Config{
		SharePath:        cluster.Storage.NFS.SharePath,
		StorageClassName: "nfs-storage", // Fixed default name
		SCEnabled:        cluster.Storage.NFS.StorageClass.Enabled,
	}

	// Set defaults
	if config.SharePath == "" {
		config.SharePath = "/share/kubernetes"
	}

	return &Service{
		cluster:     cluster,
		sshManager:  sshManager,
		config:      config,
		packageMode: packageMode,
	}
}

// GetConfig returns the NFS configuration
func (s *Service) GetConfig() *Config {
	return s.config
}
