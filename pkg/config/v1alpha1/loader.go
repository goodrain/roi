package v1alpha1

import (
	"fmt"
	"os"

	"github.com/rainbond/rainbond-offline-installer/pkg/version"
	"gopkg.in/yaml.v3"
)

// LoadConfig loads cluster configuration from a YAML file
func LoadConfig(path string) (*Cluster, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	if legacyLVMConfigured(data) {
		return nil, fmt.Errorf("storage.lvm is no longer supported; please remove it from the configuration and use NFS or existingStorageClass instead")
	}

	var cluster Cluster
	if err := yaml.Unmarshal(data, &cluster); err != nil {
		return nil, fmt.Errorf("failed to parse config file: %w", err)
	}

	// Apply defaults first (before validation)
	cluster.ApplyDefaults()

	// Auto-infer missing configuration
	cluster.AutoInfer()

	// Validate configuration (after defaults are applied)
	if err := cluster.Validate(); err != nil {
		return nil, fmt.Errorf("config validation failed: %w", err)
	}

	return &cluster, nil
}

func legacyLVMConfigured(data []byte) bool {
	var raw map[string]interface{}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return false
	}

	storage, ok := raw["storage"].(map[string]interface{})
	if !ok {
		return false
	}

	_, exists := storage["lvm"]
	return exists
}

// ApplyDefaults sets default values for unspecified fields
func (c *Cluster) ApplyDefaults() {
	// Default Kubernetes settings
	if c.Kubernetes.Version == "" {
		c.Kubernetes.Version = version.DefaultRKE2Version
	}
	if c.Kubernetes.Mirror == "" {
		c.Kubernetes.Mirror = "cn" // Default to China mirror: https://pkg.rainbond.com
	}

	// Default Rainbond settings
	if c.Rainbond.Version == "" {
		c.Rainbond.Version = version.RainbondVersion
	}

	// Rainbond namespace is hardcoded to "rbd-system" in the code

	// Default NFS settings
	// StorageClass.Enabled defaults to true if not specified
	// Other StorageClass settings use fixed defaults in the provisioner

	// Default host settings
	for i := range c.Hosts {
		if c.Hosts[i].Port == 0 {
			c.Hosts[i].Port = 22
		}
		if c.IsSingleNodeMode() && c.Hosts[i].InternalAddress == "" {
			c.Hosts[i].InternalAddress = c.Hosts[i].Address
		}
	}
}

// AutoInfer automatically infers missing configuration based on other settings
func (c *Cluster) AutoInfer() {
	// Infer rbd-gateway nodes if not specified (use first master)
	if len(c.RoleGroups.RbdGateway) == 0 && len(c.RoleGroups.Master) > 0 {
		c.RoleGroups.RbdGateway = []string{c.RoleGroups.Master[0]}
	}

	// Infer rbd-chaos nodes if not specified (use first worker or first master)
	if len(c.RoleGroups.RbdChaos) == 0 {
		if len(c.RoleGroups.Worker) > 0 {
			c.RoleGroups.RbdChaos = []string{c.RoleGroups.Worker[0]}
		} else if len(c.RoleGroups.Master) > 0 {
			c.RoleGroups.RbdChaos = []string{c.RoleGroups.Master[0]}
		}
	}

	// Infer NFS server if NFS is enabled but no server specified (internal mode only)
	if c.Storage.NFS.Enabled && !c.Storage.NFS.IsExternalNFS() && len(c.RoleGroups.NFSServer) == 0 {
		// Use the first master node as NFS server
		if len(c.RoleGroups.Master) > 0 {
			c.RoleGroups.NFSServer = []string{c.RoleGroups.Master[0]}
		}
	}

	// Infer StorageClass for MySQL if shared storage is enabled
	if c.Database.MySQL.Enabled && c.HasSharedStorageClass() {
		if c.Database.MySQL.Persistence.StorageClass == "" {
			c.Database.MySQL.Persistence.StorageClass = c.DefaultStorageClassName()
		}
	}
}

// IsSingleNodeMode checks if this is a single node deployment
func (c *Cluster) IsSingleNodeMode() bool {
	return len(c.Hosts) == 1
}
