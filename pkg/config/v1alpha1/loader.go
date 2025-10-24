package v1alpha1

import (
	"fmt"
	"os"
	"strings"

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

	// Validate configuration
	if err := cluster.Validate(); err != nil {
		return nil, fmt.Errorf("config validation failed: %w", err)
	}

	// Apply defaults
	cluster.ApplyDefaults()

	// Auto-infer missing configuration
	cluster.AutoInfer()

	return &cluster, nil
}

// ApplyDefaults sets default values for unspecified fields
func (c *Cluster) ApplyDefaults() {
	// Default Kubernetes settings
	if c.Kubernetes.Mirror == "" {
		c.Kubernetes.Mirror = "cn" // Default to China mirror: https://pkg.rainbond.com
	}

	// Default Rainbond namespace
	if c.Rainbond.Namespace == "" {
		c.Rainbond.Namespace = "rbd-system"
	}

	// Default NFS settings
	if c.Storage.NFS.Enabled && c.Storage.NFS.StorageClass.Name == "" {
		c.Storage.NFS.StorageClass.Name = "nfs-storage"
	}
	if c.Storage.NFS.Enabled && c.Storage.NFS.StorageClass.ReclaimPolicy == "" {
		c.Storage.NFS.StorageClass.ReclaimPolicy = "Delete"
	}

	// Default Harbor settings
	if c.Registry.Harbor.Enabled && c.Registry.Harbor.Version == "" {
		c.Registry.Harbor.Version = "v2.11.0"
	}
	if c.Registry.Harbor.Enabled && c.Registry.Harbor.HelmChart.Version == "" {
		c.Registry.Harbor.HelmChart.Version = "1.14.0"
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
	// Infer gateway nodes if not specified (use first master)
	if len(c.RoleGroups.Gateway) == 0 && len(c.RoleGroups.Master) > 0 {
		c.RoleGroups.Gateway = []string{c.RoleGroups.Master[0]}
	}

	// Infer chaos nodes if not specified (use first worker or first master)
	if len(c.RoleGroups.Chaos) == 0 {
		if len(c.RoleGroups.Worker) > 0 {
			c.RoleGroups.Chaos = []string{c.RoleGroups.Worker[0]}
		} else if len(c.RoleGroups.Master) > 0 {
			c.RoleGroups.Chaos = []string{c.RoleGroups.Master[0]}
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

	// Infer Harbor image hub configuration for Rainbond
	if c.Registry.Harbor.Enabled && c.Rainbond.ImageHub.Enable {
		// Extract external URL from Harbor Helm values
		if externalURL, ok := c.Registry.Harbor.HelmChart.Values["externalURL"].(string); ok {
			// Remove https:// or http:// prefix
			domain := strings.TrimPrefix(externalURL, "https://")
			domain = strings.TrimPrefix(domain, "http://")
			if c.Rainbond.ImageHub.Domain == "" {
				c.Rainbond.ImageHub.Domain = domain
			}
		}

		// Extract admin password
		if password, ok := c.Registry.Harbor.HelmChart.Values["harborAdminPassword"].(string); ok {
			if c.Rainbond.ImageHub.Password == "" {
				c.Rainbond.ImageHub.Password = password
			}
		}

		// Set default username if not specified
		if c.Rainbond.ImageHub.Username == "" {
			c.Rainbond.ImageHub.Username = "admin"
		}

		// Set default namespace if not specified
		if c.Rainbond.ImageHub.Namespace == "" {
			c.Rainbond.ImageHub.Namespace = "rainbond"
		}
	}

	// Infer StorageClass for MySQL if NFS is enabled
	if c.Database.MySQL.Enabled && c.Storage.NFS.Enabled {
		if c.Database.MySQL.Persistence.StorageClass == "" {
			c.Database.MySQL.Persistence.StorageClass = c.Storage.NFS.StorageClass.Name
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
							compConfig["storageClass"] = c.Storage.NFS.StorageClass.Name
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
