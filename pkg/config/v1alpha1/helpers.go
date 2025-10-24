package v1alpha1

import (
	"fmt"
)

// FindHost finds a host by name
func (c *Cluster) FindHost(name string) *HostConfig {
	for i := range c.Hosts {
		if c.Hosts[i].Name == name {
			return &c.Hosts[i]
		}
	}
	return nil
}

// GetHostsByRole returns all hosts for a specific role
func (c *Cluster) GetHostsByRole(role string) []*HostConfig {
	var hostNames []string

	switch role {
	case "etcd":
		hostNames = c.RoleGroups.Etcd
	case "master":
		hostNames = c.RoleGroups.Master
	case "worker":
		hostNames = c.RoleGroups.Worker
	case "gateway":
		hostNames = c.RoleGroups.Gateway
	case "chaos":
		hostNames = c.RoleGroups.Chaos
	case "nfs-server":
		hostNames = c.RoleGroups.NFSServer
	case "registry":
		hostNames = c.RoleGroups.Registry
	default:
		return nil
	}

	return c.findHostsByNames(hostNames)
}

// GetEtcdHosts returns etcd nodes
func (c *Cluster) GetEtcdHosts() []*HostConfig {
	return c.GetHostsByRole("etcd")
}

// GetMasterHosts returns master nodes
func (c *Cluster) GetMasterHosts() []*HostConfig {
	return c.GetHostsByRole("master")
}

// GetWorkerHosts returns worker nodes
func (c *Cluster) GetWorkerHosts() []*HostConfig {
	return c.GetHostsByRole("worker")
}

// GetGatewayHosts returns Rainbond gateway nodes
func (c *Cluster) GetGatewayHosts() []*HostConfig {
	return c.GetHostsByRole("gateway")
}

// GetChaosHosts returns Rainbond chaos nodes
func (c *Cluster) GetChaosHosts() []*HostConfig {
	return c.GetHostsByRole("chaos")
}

// GetNFSServerHost returns the NFS server node (only one allowed)
func (c *Cluster) GetNFSServerHost() *HostConfig {
	hosts := c.GetHostsByRole("nfs-server")
	if len(hosts) > 0 {
		return hosts[0]
	}
	return nil
}

// GetRegistryHosts returns Harbor registry nodes
func (c *Cluster) GetRegistryHosts() []*HostConfig {
	return c.GetHostsByRole("registry")
}

// GetAllHosts returns all hosts
func (c *Cluster) GetAllHosts() []*HostConfig {
	hosts := make([]*HostConfig, len(c.Hosts))
	for i := range c.Hosts {
		hosts[i] = &c.Hosts[i]
	}
	return hosts
}

// GetControlPlaneHosts returns all control plane nodes (etcd + master)
func (c *Cluster) GetControlPlaneHosts() []*HostConfig {
	hostMap := make(map[string]*HostConfig)

	// Add all etcd nodes
	for _, host := range c.GetEtcdHosts() {
		hostMap[host.Name] = host
	}

	// Add all master nodes
	for _, host := range c.GetMasterHosts() {
		hostMap[host.Name] = host
	}

	// Convert map to slice
	hosts := make([]*HostConfig, 0, len(hostMap))
	for _, host := range hostMap {
		hosts = append(hosts, host)
	}

	return hosts
}

// GetFirstMaster returns the first master node
func (c *Cluster) GetFirstMaster() *HostConfig {
	masters := c.GetMasterHosts()
	if len(masters) > 0 {
		return masters[0]
	}
	return nil
}

// GetLVMConfig gets LVM configuration for a specific node
func (c *Cluster) GetLVMConfig(nodeName string) *NodeLVMConfig {
	if !c.Storage.LVM.Enabled {
		return nil
	}
	if config, exists := c.Storage.LVM.Configs[nodeName]; exists {
		return &config
	}
	return nil
}

// HasRole checks if a host has a specific role
func (c *Cluster) HasRole(hostName, role string) bool {
	hosts := c.GetHostsByRole(role)
	for _, host := range hosts {
		if host.Name == hostName {
			return true
		}
	}
	return false
}

// IsProductionMode checks if this is a production deployment
// Production mode: multi-node cluster with external MySQL and Harbor
func (c *Cluster) IsProductionMode() bool {
	return !c.IsSingleNodeMode() &&
		c.Database.MySQL.Enabled &&
		c.Registry.Harbor.Enabled
}

// GetNFSServerIP returns the NFS server IP address
func (c *Cluster) GetNFSServerIP() string {
	nfsHost := c.GetNFSServerHost()
	if nfsHost == nil {
		return ""
	}
	// Use internal address for NFS server
	return nfsHost.InternalAddress
}

// GetHarborExternalURL returns the Harbor external URL from Helm values
func (c *Cluster) GetHarborExternalURL() string {
	if !c.Registry.Harbor.Enabled {
		return ""
	}
	if externalURL, ok := c.Registry.Harbor.HelmChart.Values["externalURL"].(string); ok {
		return externalURL
	}
	return ""
}

// GetHarborAdminPassword returns the Harbor admin password from Helm values
func (c *Cluster) GetHarborAdminPassword() string {
	if !c.Registry.Harbor.Enabled {
		return ""
	}
	if password, ok := c.Registry.Harbor.HelmChart.Values["harborAdminPassword"].(string); ok {
		return password
	}
	return "Harbor12345" // Default password
}

// findHostsByNames is a helper function to find hosts by their names
func (c *Cluster) findHostsByNames(names []string) []*HostConfig {
	hosts := make([]*HostConfig, 0, len(names))
	for _, name := range names {
		if host := c.FindHost(name); host != nil {
			hosts = append(hosts, host)
		}
	}
	return hosts
}

// GenerateSingleNodeConfig generates a minimal configuration for single-node deployment
func GenerateSingleNodeConfig(hostIP, user, keyPath string) *Cluster {
	nodeName := "node1"

	cluster := &Cluster{
		Hosts: []HostConfig{
				{
					Name:            nodeName,
					Address:         hostIP,
					InternalAddress: hostIP,
					User:            user,
					Password:        "changeme",  // Default password, should be changed
					Port:            22,
					Arch:            "amd64",
				},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{nodeName},
			Master: []string{nodeName},
			// Worker is not included - single node runs as server only
		},
		System: SystemConfig{
			Timezone:        "Asia/Shanghai",
			SkipConfigureOS: false,
		},
		Kubernetes: KubernetesConfig{
			Version: "v1.30.4+rke2r1",
			Mirror:  "cn",
		},
		Storage: StorageConfig{
			LVM: LVMConfig{
				Enabled: false,
			},
			NFS: NFSConfig{
				Enabled: false,
			},
		},
		Registry: RegistryConfig{
			Harbor: HarborConfig{
				Enabled: false,
			},
		},
		Database: DatabaseConfig{
			MySQL: MySQLConfig{
				Enabled: false,
			},
		},
		Rainbond: RainbondConfig{
			Version:   "v6.3.4-release",
			Namespace: "rbd-system",
			ImageHub: ImageHubConfig{
				Enable: false, // Use Rainbond's built-in registry
			},
		},
	}

	return cluster
}

// GetHostRoles returns all roles assigned to a host
func (c *Cluster) GetHostRoles(hostName string) []string {
	roles := []string{}

	// Check each role group
	for _, etcdNode := range c.RoleGroups.Etcd {
		if etcdNode == hostName {
			roles = append(roles, "etcd")
			break
		}
	}

	for _, masterNode := range c.RoleGroups.Master {
		if masterNode == hostName {
			roles = append(roles, "master")
			break
		}
	}

	for _, workerNode := range c.RoleGroups.Worker {
		if workerNode == hostName {
			roles = append(roles, "worker")
			break
		}
	}

	for _, gatewayNode := range c.RoleGroups.Gateway {
		if gatewayNode == hostName {
			roles = append(roles, "gateway")
			break
		}
	}

	for _, chaosNode := range c.RoleGroups.Chaos {
		if chaosNode == hostName {
			roles = append(roles, "chaos")
			break
		}
	}

	for _, nfsNode := range c.RoleGroups.NFSServer {
		if nfsNode == hostName {
			roles = append(roles, "nfs-server")
			break
		}
	}

	for _, registryNode := range c.RoleGroups.Registry {
		if registryNode == hostName {
			roles = append(roles, "registry")
			break
		}
	}

	return roles
}

// SaveToFile saves the cluster configuration to a YAML file
func (c *Cluster) SaveToFile(path string) error {
	data, err := MarshalYAML(c)
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	if err := WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}

	return nil
}
