package v1alpha1

import (
	"fmt"
	"strings"
)

// Validate validates the cluster configuration
func (c *Cluster) Validate() error {
	var errs []string

	// Validate hosts
	if err := c.validateHosts(); err != nil {
		errs = append(errs, err.Error())
	}

	// Validate role groups
	if err := c.validateRoleGroups(); err != nil {
		errs = append(errs, err.Error())
	}

	// Validate Kubernetes config
	if err := c.validateKubernetes(); err != nil {
		errs = append(errs, err.Error())
	}

	// Validate storage config
	if err := c.validateStorage(); err != nil {
		errs = append(errs, err.Error())
	}

	// Validate registry config
	if err := c.validateRegistry(); err != nil {
		errs = append(errs, err.Error())
	}

	// Validate database config
	if err := c.validateDatabase(); err != nil {
		errs = append(errs, err.Error())
	}

	// Validate Rainbond config
	if err := c.validateRainbond(); err != nil {
		errs = append(errs, err.Error())
	}

	if len(errs) > 0 {
		return fmt.Errorf("validation errors:\n  - %s", strings.Join(errs, "\n  - "))
	}

	return nil
}

func (c *Cluster) validateHosts() error {
	var errs []string

	if len(c.Hosts) == 0 {
		return fmt.Errorf("spec.hosts: at least one host is required")
	}

	hostNames := make(map[string]bool)
	addresses := make(map[string]bool)
	internalAddresses := make(map[string]bool)
	requireInternalAddress := len(c.Hosts) > 1

	for i, host := range c.Hosts {
		// Check name uniqueness
		if host.Name == "" {
			errs = append(errs, fmt.Sprintf("spec.hosts[%d].name is required", i))
		} else {
			// 检查节点名不包含大写字母（Kubernetes 节点名必须是小写）
			if host.Name != strings.ToLower(host.Name) {
				errs = append(errs, fmt.Sprintf("spec.hosts[%d].name: '%s' contains uppercase letters. Kubernetes node names must be lowercase. Please use '%s' instead", i, host.Name, strings.ToLower(host.Name)))
			}
			if hostNames[host.Name] {
				errs = append(errs, fmt.Sprintf("spec.hosts[%d].name: duplicate host name '%s'", i, host.Name))
			}
		}
		hostNames[host.Name] = true

		// Check address
		if host.Address == "" {
			errs = append(errs, fmt.Sprintf("spec.hosts[%d].address is required", i))
		} else if addresses[host.Address] {
			errs = append(errs, fmt.Sprintf("spec.hosts[%d].address: duplicate address '%s'", i, host.Address))
		}
		addresses[host.Address] = true

		// Check internalAddress for multi-node clusters
		if requireInternalAddress {
			if host.InternalAddress == "" {
				errs = append(errs, fmt.Sprintf("spec.hosts[%d].internalAddress is required for multi-node clusters", i))
			} else if internalAddresses[host.InternalAddress] {
				errs = append(errs, fmt.Sprintf("spec.hosts[%d].internalAddress: duplicate internalAddress '%s'", i, host.InternalAddress))
			}
			internalAddresses[host.InternalAddress] = true
		}

		// Check user
		if host.User == "" {
			errs = append(errs, fmt.Sprintf("spec.hosts[%d].user is required", i))
		}

		// Check password (required for SSH authentication)
		if host.Password == "" {
			errs = append(errs, fmt.Sprintf("spec.hosts[%d].password is required", i))
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}

	return nil
}

func (c *Cluster) validateRoleGroups() error {
	var errs []string

	hostMap := make(map[string]bool)
	for _, host := range c.Hosts {
		hostMap[host.Name] = true
	}

	// Helper function to validate role group
	validateRole := func(roleName string, nodes []string) {
		for _, nodeName := range nodes {
			// 检查节点名不包含大写字母
			if nodeName != strings.ToLower(nodeName) {
				errs = append(errs, fmt.Sprintf("spec.roleGroups.%s: node name '%s' contains uppercase letters. Please use '%s' instead", roleName, nodeName, strings.ToLower(nodeName)))
			}
			if !hostMap[nodeName] {
				errs = append(errs, fmt.Sprintf("spec.roleGroups.%s: node '%s' not found in hosts", roleName, nodeName))
			}
		}
	}

	// Validate etcd nodes
	if len(c.RoleGroups.Etcd) > 0 {
		if len(c.RoleGroups.Etcd)%2 == 0 {
			errs = append(errs, fmt.Sprintf("spec.roleGroups.etcd: etcd cluster must contain an odd number of nodes to maintain quorum (got %d)", len(c.RoleGroups.Etcd)))
		}
		validateRole("etcd", c.RoleGroups.Etcd)
	}

	// Validate master nodes (required)
	if len(c.RoleGroups.Master) == 0 {
		errs = append(errs, "spec.roleGroups.master: at least one master node is required")
	} else {
		validateRole("master", c.RoleGroups.Master)
	}

	// Validate worker nodes
	if len(c.RoleGroups.Worker) > 0 {
		validateRole("worker", c.RoleGroups.Worker)
	}

	// Validate rbd-gateway nodes
	if len(c.RoleGroups.RbdGateway) > 0 {
		validateRole("rbd-gateway", c.RoleGroups.RbdGateway)
	}

	// Validate rbd-chaos nodes
	if len(c.RoleGroups.RbdChaos) > 0 {
		validateRole("rbd-chaos", c.RoleGroups.RbdChaos)
	}

	// Validate NFS server (only one allowed)
	if c.Storage.NFS.IsExternalNFS() {
		// External NFS mode: roleGroups.nfs-server should not be set
		if len(c.RoleGroups.NFSServer) > 0 {
			errs = append(errs, "spec.roleGroups.nfs-server: cannot be set when using external NFS server (storage.nfs.server). Please remove roleGroups.nfs-server from your configuration")
		}
	} else {
		if len(c.RoleGroups.NFSServer) > 1 {
			errs = append(errs, "spec.roleGroups.nfs-server: only one NFS server node is allowed")
		} else if len(c.RoleGroups.NFSServer) == 1 {
			validateRole("nfs-server", c.RoleGroups.NFSServer)
		}
	}

	// Validate registry nodes
	if len(c.RoleGroups.Registry) > 0 {
		validateRole("registry", c.RoleGroups.Registry)
	}

	// Validate etcd and master relationship
	// At least one node must be in both etcd and master groups (full-server node)
	if len(c.RoleGroups.Etcd) > 0 && len(c.RoleGroups.Master) > 0 {
		hasFullServer := false
		for _, etcdNode := range c.RoleGroups.Etcd {
			for _, masterNode := range c.RoleGroups.Master {
				if etcdNode == masterNode {
					hasFullServer = true
					break
				}
			}
			if hasFullServer {
				break
			}
		}

		if !hasFullServer {
			errs = append(errs, "spec.roleGroups: at least one node must be in both 'etcd' and 'master' groups. "+
				"Pure etcd-only and control-plane-only separation is not supported. "+
				"Example: roleGroups.etcd=[node1,node2] and roleGroups.master=[node1,node3] where node1 is a full-server node")
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}

	return nil
}

func (c *Cluster) validateKubernetes() error {
	var errs []string

	// Validate version
	if c.Kubernetes.Version == "" {
		errs = append(errs, "spec.kubernetes.version is required")
	}

	// Validate mirror
	if c.Kubernetes.Mirror != "" && c.Kubernetes.Mirror != "cn" && c.Kubernetes.Mirror != "official" {
		errs = append(errs, fmt.Sprintf("spec.kubernetes.mirror: invalid value '%s', must be 'cn' or 'official'", c.Kubernetes.Mirror))
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}

	return nil
}

func (c *Cluster) validateStorage() error {
	var errs []string

	if c.Storage.NFS.Enabled && c.Storage.ExistingStorageClass.Enabled {
		errs = append(errs, "spec.storage.nfs.enabled and spec.storage.existingStorageClass.enabled cannot both be enabled")
	}

	if c.Storage.ExistingStorageClass.Enabled && c.Storage.ExistingStorageClass.Name == "" {
		errs = append(errs, "spec.storage.existingStorageClass.name is required when existingStorageClass is enabled")
	}

	// Validate LVM config (simplified auto-config)
	if c.Storage.LVM.Enabled {
		// nodeDevices is required when LVM is enabled
		if len(c.Storage.LVM.NodeDevices) == 0 {
			errs = append(errs, "spec.storage.lvm.nodeDevices is required when LVM is enabled")
		} else {
			// Build a set of valid host names
			validHosts := make(map[string]bool)
			for _, host := range c.Hosts {
				validHosts[host.Name] = true
			}

			// Validate each node in nodeDevices
			for nodeName, devices := range c.Storage.LVM.NodeDevices {
				// Check if node exists in hosts
				if !validHosts[nodeName] {
					errs = append(errs, fmt.Sprintf("spec.storage.lvm.nodeDevices: node '%s' not found in hosts", nodeName))
				}
				// Check if devices list is not empty
				if len(devices) == 0 {
					errs = append(errs, fmt.Sprintf("spec.storage.lvm.nodeDevices.%s: devices list cannot be empty", nodeName))
				}
			}
		}

		// Check if using percentage-based allocation
		if c.Storage.LVM.RKE2Size == "" && c.Storage.LVM.RainbondSize == "" {
			// Using percentages
			if c.Storage.LVM.RKE2Percentage == 0 && c.Storage.LVM.RainbondPercentage == 0 {
				// Use defaults (70/30) - no error
			} else {
				// Validate percentages sum to 100
				total := c.Storage.LVM.RKE2Percentage + c.Storage.LVM.RainbondPercentage
				if total != 100 {
					errs = append(errs, fmt.Sprintf("spec.storage.lvm: RKE2Percentage + RainbondPercentage must equal 100 (got %d)", total))
				}
				if c.Storage.LVM.RKE2Percentage < 0 || c.Storage.LVM.RKE2Percentage > 100 {
					errs = append(errs, "spec.storage.lvm.rke2Percentage must be between 0 and 100")
				}
				if c.Storage.LVM.RainbondPercentage < 0 || c.Storage.LVM.RainbondPercentage > 100 {
					errs = append(errs, "spec.storage.lvm.rainbondPercentage must be between 0 and 100")
				}
			}
		}
	}

	// Validate NFS config
	if c.Storage.NFS.Enabled {
		if c.Storage.NFS.SharePath == "" {
			errs = append(errs, "spec.storage.nfs.sharePath is required when NFS is enabled")
		}

		if c.Storage.NFS.IsExternalNFS() {
			// External NFS mode: no need for roleGroups.nfs-server
			// The external server IP is already specified in nfs.server
		} else {
			// Internal NFS mode: require nfs-server role
			if len(c.RoleGroups.NFSServer) == 0 {
				errs = append(errs, "spec.storage.nfs: NFS server node must be specified in roleGroups.nfs-server, or set nfs.server for external NFS")
			}
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}

	return nil
}

func (c *Cluster) validateRegistry() error {
	var errs []string

	if c.Registry.Harbor.Enabled && c.Registry.External.Enabled {
		errs = append(errs, "spec.registry.harbor.enabled and spec.registry.external.enabled cannot both be enabled")
	}

	if c.Registry.External.Enabled {
		if c.Registry.External.Domain == "" {
			errs = append(errs, "spec.registry.external.domain is required when external registry is enabled")
		}
		if c.Registry.External.Namespace == "" {
			errs = append(errs, "spec.registry.external.namespace is required when external registry is enabled")
		}
		if c.Registry.External.Username == "" {
			errs = append(errs, "spec.registry.external.username is required when external registry is enabled")
		}
		if c.Registry.External.Password == "" {
			errs = append(errs, "spec.registry.external.password is required when external registry is enabled")
		}
	}

	// Validate Harbor config
	if c.Registry.Harbor.Enabled {
		// Single node mode cannot use external Harbor
		if c.IsSingleNodeMode() {
			errs = append(errs, "spec.registry.harbor: Harbor cannot be enabled in single-node mode (use built-in registry instead)")
		}

		if c.Registry.Harbor.Version == "" {
			errs = append(errs, "spec.registry.harbor.version is required when Harbor is enabled")
		}

		// Check if registry nodes are specified
		if len(c.RoleGroups.Registry) == 0 {
			errs = append(errs, "spec.registry.harbor: at least one dedicated registry node is required")
		}

		// Validate registry nodes are standalone (not used for other roles)
		// Registry nodes must be dedicated for Harbor (Docker Compose deployment)
		for _, registryNode := range c.RoleGroups.Registry {
			// Check if this node has any other role
			hasOtherRole := false
			otherRoles := []string{}

			if contains(c.RoleGroups.Etcd, registryNode) {
				hasOtherRole = true
				otherRoles = append(otherRoles, "etcd")
			}
			if contains(c.RoleGroups.Master, registryNode) {
				hasOtherRole = true
				otherRoles = append(otherRoles, "master")
			}
			if contains(c.RoleGroups.Worker, registryNode) {
				hasOtherRole = true
				otherRoles = append(otherRoles, "worker")
			}
			if contains(c.RoleGroups.RbdGateway, registryNode) {
				hasOtherRole = true
				otherRoles = append(otherRoles, "rbd-gateway")
			}
			if contains(c.RoleGroups.RbdChaos, registryNode) {
				hasOtherRole = true
				otherRoles = append(otherRoles, "rbd-chaos")
			}
			if contains(c.RoleGroups.NFSServer, registryNode) {
				hasOtherRole = true
				otherRoles = append(otherRoles, "nfs-server")
			}

			if hasOtherRole {
				errs = append(errs, fmt.Sprintf(
					"spec.roleGroups.registry: node '%s' cannot be a registry node and also have other roles (%s). "+
						"Harbor requires dedicated nodes (Docker Compose deployment is incompatible with Kubernetes nodes)",
					registryNode, strings.Join(otherRoles, ", ")))
			}
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}

	return nil
}

// contains checks if a string slice contains a specific string
func contains(slice []string, str string) bool {
	for _, s := range slice {
		if s == str {
			return true
		}
	}
	return false
}

func (c *Cluster) validateDatabase() error {
	var errs []string

	// Validate mutual exclusivity: mysql and custom cannot both be enabled
	if c.Database.MySQL.Enabled && c.Database.Custom.Enabled {
		errs = append(errs, "spec.database: mysql.enabled and custom.enabled cannot both be true, please choose one")
	}

	// Validate MySQL config
	if c.Database.MySQL.Enabled {
		if c.Database.MySQL.MasterPassword == "" {
			errs = append(errs, "spec.database.mysql.masterPassword is required when MySQL is enabled")
		}

		if c.Database.MySQL.ReplicationPassword == "" {
			errs = append(errs, "spec.database.mysql.replicationPassword is required when MySQL is enabled")
		}

		// MySQL requires NFS for persistence in production mode
		// 只有当用户显式启用persistence时才检查NFS
		if !c.IsSingleNodeMode() && c.Database.MySQL.Persistence.Enabled != nil && *c.Database.MySQL.Persistence.Enabled && !c.Storage.NFS.Enabled {
			errs = append(errs, "spec.database.mysql: NFS storage must be enabled for MySQL persistence in multi-node mode")
		}
	}

	// Validate custom database config
	if c.Database.Custom.Enabled {
		// Validate console database
		if c.Database.Custom.Console.Host == "" {
			errs = append(errs, "spec.database.custom.console.host is required when custom database is enabled")
		}
		if c.Database.Custom.Console.Database == "" {
			errs = append(errs, "spec.database.custom.console.database is required when custom database is enabled")
		}
		if c.Database.Custom.Console.Username == "" {
			errs = append(errs, "spec.database.custom.console.username is required when custom database is enabled")
		}
		if c.Database.Custom.Console.Password == "" {
			errs = append(errs, "spec.database.custom.console.password is required when custom database is enabled")
		}

		// Validate region database
		if c.Database.Custom.Region.Host == "" {
			errs = append(errs, "spec.database.custom.region.host is required when custom database is enabled")
		}
		if c.Database.Custom.Region.Database == "" {
			errs = append(errs, "spec.database.custom.region.database is required when custom database is enabled")
		}
		if c.Database.Custom.Region.Username == "" {
			errs = append(errs, "spec.database.custom.region.username is required when custom database is enabled")
		}
		if c.Database.Custom.Region.Password == "" {
			errs = append(errs, "spec.database.custom.region.password is required when custom database is enabled")
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}

	return nil
}

func (c *Cluster) validateRainbond() error {
	var errs []string

	// Validate Rainbond version
	if c.Rainbond.Version == "" {
		errs = append(errs, "spec.rainbond.version is required")
	}

	// TODO: Harbor installation - to be implemented later
	// Image hub validation removed as Harbor is not yet implemented

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}

	return nil
}
