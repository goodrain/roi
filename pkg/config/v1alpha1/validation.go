package v1alpha1

import (
	"fmt"
	"net"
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
	bootstrapCount := 0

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

		if host.Bootstrap {
			bootstrapCount++
		}
	}

	if bootstrapCount > 1 {
		errs = append(errs, "spec.hosts: only one host may set bootstrap: true")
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
		seenNodes := make(map[string]bool)
		for _, nodeName := range nodes {
			// 检查节点名不包含大写字母
			if nodeName != strings.ToLower(nodeName) {
				errs = append(errs, fmt.Sprintf("spec.roleGroups.%s: node name '%s' contains uppercase letters. Please use '%s' instead", roleName, nodeName, strings.ToLower(nodeName)))
			}
			if seenNodes[nodeName] {
				errs = append(errs, fmt.Sprintf("spec.roleGroups.%s: duplicate node '%s'", roleName, nodeName))
			}
			seenNodes[nodeName] = true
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
	} else if !c.IsSingleNodeMode() {
		errs = append(errs, "spec.roleGroups.worker: at least one worker node is required for multi-node clusters")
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
			errs = append(errs, "spec.roleGroups.nfs-server: only one NFS node is allowed")
		} else if len(c.RoleGroups.NFSServer) == 1 {
			validateRole("nfs-server", c.RoleGroups.NFSServer)
		}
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

	if bootstrap := c.GetBootstrapHost(); bootstrap != nil && !c.IsFullServerNode(bootstrap.Name) {
		errs = append(errs, fmt.Sprintf("spec.hosts[%s].bootstrap: bootstrap host must belong to both roleGroups.etcd and roleGroups.master", bootstrap.Name))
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

	if c.Kubernetes.CNI != "" && !isValidCNI(c.Kubernetes.CNI) {
		errs = append(errs, "spec.kubernetes.cni must be one of 'canal', 'calico', 'cilium', 'flannel', 'none', or 'multus,<plugin>'")
	}

	if !isValidRegistrationAddress(c.Kubernetes.RegistrationAddress) {
		errs = append(errs, "spec.kubernetes.registrationAddress must be an IP address or DNS hostname without a scheme, port, path, or surrounding whitespace")
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}

	return nil
}

func isValidCNI(cni string) bool {
	validPrimary := map[string]bool{
		"canal":   true,
		"calico":  true,
		"cilium":  true,
		"flannel": true,
		"none":    true,
	}

	plugins := strings.Split(cni, ",")
	if len(plugins) == 1 {
		return validPrimary[plugins[0]]
	}

	return len(plugins) == 2 && plugins[0] == "multus" && plugins[1] != "none" && validPrimary[plugins[1]]
}

func isValidRegistrationAddress(address string) bool {
	if address == "" {
		return true
	}
	if address != strings.TrimSpace(address) {
		return false
	}
	if net.ParseIP(address) != nil {
		return true
	}
	if len(address) > 253 {
		return false
	}

	for _, label := range strings.Split(address, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, char := range label {
			if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') &&
				(char < '0' || char > '9') && char != '-' {
				return false
			}
		}
	}

	return true
}

func (c *Cluster) validateStorage() error {
	var errs []string

	if c.Storage.NFS.Enabled && c.Storage.ExistingStorageClass.Enabled {
		errs = append(errs, "spec.storage.nfs.enabled and spec.storage.existingStorageClass.enabled cannot both be enabled")
	}

	if c.Storage.ExistingStorageClass.Enabled && c.Storage.ExistingStorageClass.Name == "" {
		errs = append(errs, "spec.storage.existingStorageClass.name is required when existingStorageClass is enabled")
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
			// Internal NFS mode: require explicit nfs-server role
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

	if c.Registry.External.Enabled {
		if c.Registry.External.Domain == "" {
			errs = append(errs, "spec.registry.external.domain is required when external registry is enabled")
		} else {
			if strings.Contains(c.Registry.External.Domain, "://") {
				errs = append(errs, "spec.registry.external.domain must not include http:// or https://; set registry.external.scheme instead")
			} else if strings.Contains(c.Registry.External.Domain, "/") {
				errs = append(errs, "spec.registry.external.domain must be a registry host or host:port without a path")
			}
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
		if c.Registry.External.Scheme != "http" && c.Registry.External.Scheme != "https" {
			errs = append(errs, "spec.registry.external.scheme must be either 'http' or 'https'")
		}
		if c.Registry.External.Scheme == "http" && c.Registry.External.InsecureSkipVerify {
			errs = append(errs, "spec.registry.external.insecureSkipVerify only applies to HTTPS; remove it when registry.external.scheme is http")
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

		if strings.TrimSpace(c.Database.MySQL.Persistence.StorageClass) != "" {
			errs = append(errs, "spec.database.mysql.persistence.storageClass is not supported; configure spec.storage.nfs.storageClass.enabled=true or spec.storage.existingStorageClass instead")
		}

		persistenceEnabled := c.Database.MySQL.Persistence.Enabled == nil || *c.Database.MySQL.Persistence.Enabled

		if !c.IsSingleNodeMode() && persistenceEnabled && !c.HasSharedStorageClass() {
			errs = append(errs, "spec.database.mysql: multi-node MySQL persistence requires a shared storage source; enable spec.storage.nfs.storageClass.enabled=true or configure spec.storage.existingStorageClass, or set spec.database.mysql.persistence.enabled=false")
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

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}

	return nil
}
