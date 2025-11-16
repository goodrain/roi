package v1alpha1

import (
	"fmt"
	"os"

	"github.com/rainbond/rainbond-offline-installer/pkg/constants"
	"gopkg.in/yaml.v3"
)

// LoadConfig loads cluster configuration from a YAML file
func LoadConfig(path string) (*Cluster, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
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

// ApplyDefaults sets default values for unspecified fields
func (c *Cluster) ApplyDefaults() {
	// Default Kubernetes settings
	if c.Kubernetes.Version == "" {
		c.Kubernetes.Version = constants.DefaultRKE2Version
	}
	if c.Kubernetes.Mirror == "" {
		c.Kubernetes.Mirror = "cn" // Default to China mirror: https://pkg.rainbond.com
	}

	// Default Rainbond settings
	if c.Rainbond.Version == "" {
		c.Rainbond.Version = constants.DefaultRainbondVersion
	}

	// Rainbond namespace is hardcoded to "rbd-system" in the code

	// Default NFS settings
	// StorageClass.Enabled defaults to true if not specified
	// Other StorageClass settings use fixed defaults in the provisioner

	// Default Harbor settings
	if c.Registry.Harbor.Enabled {
		if c.Registry.Harbor.Version == "" {
			c.Registry.Harbor.Version = constants.DefaultHarborVersion
		}
		if c.Registry.Harbor.Protocol == "" {
			c.Registry.Harbor.Protocol = "http" // Default to HTTP for simplicity
		}
		if c.Registry.Harbor.AdminPassword == "" {
			c.Registry.Harbor.AdminPassword = "Harbor12345"
		}
		if c.Registry.Harbor.DataDir == "" {
			c.Registry.Harbor.DataDir = "/mnt/registry"
		}
		// Default domain to first registry node IP if not specified
		if c.Registry.Harbor.Domain == "" {
			registryHosts := c.GetRegistryHosts()
			if len(registryHosts) > 0 {
				c.Registry.Harbor.Domain = registryHosts[0].Address
			}
		}
	}

	// Default MySQL settings
	if c.Database.MySQL.Enabled && c.Database.MySQL.Persistence.Size == "" {
		c.Database.MySQL.Persistence.Size = "20Gi"
	}

	// Default host settings
	for i := range c.Hosts {
		if c.Hosts[i].Port == 0 {
			c.Hosts[i].Port = 22
		}
		if c.Hosts[i].Arch == "" {
			c.Hosts[i].Arch = "amd64"
		}
		if c.Hosts[i].InternalAddress == "" {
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

	// Infer registry nodes if Harbor is enabled but no registry role specified
	if c.Registry.Harbor.Enabled && len(c.RoleGroups.Registry) == 0 {
		if len(c.RoleGroups.Master) > 0 {
			c.RoleGroups.Registry = []string{c.RoleGroups.Master[0]}
		}
	}

	// Infer NFS server if NFS is enabled but no server specified
	if c.Storage.NFS.Enabled && len(c.RoleGroups.NFSServer) == 0 {
		// Use the first master node as NFS server
		if len(c.RoleGroups.Master) > 0 {
			c.RoleGroups.NFSServer = []string{c.RoleGroups.Master[0]}
		}
	}

	// TODO: Harbor installation - to be implemented later
	// Harbor image hub configuration inference removed

	// Infer StorageClass for MySQL if NFS is enabled
	if c.Database.MySQL.Enabled && c.Storage.NFS.Enabled {
		if c.Database.MySQL.Persistence.StorageClass == "" {
			c.Database.MySQL.Persistence.StorageClass = "nfs-storage" // Fixed NFS SC name
		}
	}

	// Infer StorageClass for Harbor if NFS is enabled
	if c.Registry.Harbor.Enabled && c.Storage.NFS.Enabled {
		if persistence, ok := c.Registry.Harbor.HelmChart.Values["persistence"].(map[string]interface{}); ok {
			if pvc, ok := persistence["persistentVolumeClaim"].(map[string]interface{}); ok {
				// Set StorageClass for all Harbor components if not specified
				for _, component := range []string{"registry", "database", "redis", "trivy"} {
					if compConfig, ok := pvc[component].(map[string]interface{}); ok {
						if _, hasStorageClass := compConfig["storageClass"]; !hasStorageClass {
							compConfig["storageClass"] = "nfs-storage" // Fixed NFS SC name
						}
					}
				}
			}
		}
	}
}

// IsSingleNodeMode checks if this is a single node deployment
func (c *Cluster) IsSingleNodeMode() bool {
	return len(c.Hosts) == 1
}
