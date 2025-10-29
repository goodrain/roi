package nfs

import (
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// Service handles NFS operations
type Service struct {
	cluster    *v1alpha1.Cluster
	sshManager scope.SSHManager
	config     *Config
}

// NewService creates a new NFS service
func NewService(cluster *v1alpha1.Cluster, sshManager scope.SSHManager) *Service {
	config := &Config{
		SharePath:        cluster.Storage.NFS.SharePath,
		StorageClassName: cluster.Storage.NFS.StorageClass.Name,
		IsDefaultSC:      cluster.Storage.NFS.StorageClass.IsDefault,
		ReclaimPolicy:    cluster.Storage.NFS.StorageClass.ReclaimPolicy,
		ArchiveOnDelete:  cluster.Storage.NFS.StorageClass.ArchiveOnDelete,
	}

	// Set defaults
	if config.SharePath == "" {
		config.SharePath = "/share/kubernetes"
	}
	if config.StorageClassName == "" {
		config.StorageClassName = "nfs-storage"
	}
	if config.ReclaimPolicy == "" {
		config.ReclaimPolicy = "Delete"
	}

	return &Service{
		cluster:    cluster,
		sshManager: sshManager,
		config:     config,
	}
}

// GetConfig returns the NFS configuration
func (s *Service) GetConfig() *Config {
	return s.config
}
