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

	for i, host := range c.Hosts {
		// Check name uniqueness
		if host.Name == "" {
			errs = append(errs, fmt.Sprintf("spec.hosts[%d].name is required", i))
		} else if hostNames[host.Name] {
			errs = append(errs, fmt.Sprintf("spec.hosts[%d].name: duplicate host name '%s'", i, host.Name))
		}
		hostNames[host.Name] = true

		// Check address
		if host.Address == "" {
			errs = append(errs, fmt.Sprintf("spec.hosts[%d].address is required", i))
		} else if addresses[host.Address] {
			errs = append(errs, fmt.Sprintf("spec.hosts[%d].address: duplicate address '%s'", i, host.Address))
		}
		addresses[host.Address] = true

		// Check user
		if host.User == "" {
			errs = append(errs, fmt.Sprintf("spec.hosts[%d].user is required", i))
		}

		// Check password (required for SSH authentication)
		if host.Password == "" {
			errs = append(errs, fmt.Sprintf("spec.hosts[%d].password is required", i))
		}

		// Check arch
		if host.Arch != "" && host.Arch != "amd64" && host.Arch != "arm64" {
			errs = append(errs, fmt.Sprintf("spec.hosts[%d].arch: invalid value '%s', must be 'amd64' or 'arm64'", i, host.Arch))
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
			if !hostMap[nodeName] {
				errs = append(errs, fmt.Sprintf("spec.roleGroups.%s: node '%s' not found in hosts", roleName, nodeName))
			}
		}
	}

	// Validate etcd nodes
	if len(c.RoleGroups.Etcd) > 0 {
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

	// Validate gateway nodes
	if len(c.RoleGroups.Gateway) > 0 {
		validateRole("gateway", c.RoleGroups.Gateway)
	}

	// Validate chaos nodes
	if len(c.RoleGroups.Chaos) > 0 {
		validateRole("chaos", c.RoleGroups.Chaos)
	}

	// Validate NFS server (only one allowed)
	if len(c.RoleGroups.NFSServer) > 1 {
		errs = append(errs, "spec.roleGroups.nfs-server: only one NFS server node is allowed")
	} else if len(c.RoleGroups.NFSServer) == 1 {
		validateRole("nfs-server", c.RoleGroups.NFSServer)
	}

	// Validate registry nodes
	if len(c.RoleGroups.Registry) > 0 {
		validateRole("registry", c.RoleGroups.Registry)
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

	// Validate LVM config
	if c.Storage.LVM.Enabled {
		if len(c.Storage.LVM.Configs) == 0 {
			errs = append(errs, "spec.storage.lvm.configs is required when LVM is enabled")
		}

		hostMap := make(map[string]bool)
		for _, host := range c.Hosts {
			hostMap[host.Name] = true
		}

		for nodeName, lvmConfig := range c.Storage.LVM.Configs {
			// Check if node exists
			if !hostMap[nodeName] {
				errs = append(errs, fmt.Sprintf("spec.storage.lvm.configs['%s']: node not found in hosts", nodeName))
				continue
			}

			// Check devices
			if len(lvmConfig.Devices) == 0 {
				errs = append(errs, fmt.Sprintf("spec.storage.lvm.configs['%s'].devices: at least one device is required", nodeName))
			}

			// Check VG name
			if lvmConfig.VGName == "" {
				errs = append(errs, fmt.Sprintf("spec.storage.lvm.configs['%s'].vgName is required", nodeName))
			}

			// Check LVs
			if len(lvmConfig.LVs) == 0 {
				errs = append(errs, fmt.Sprintf("spec.storage.lvm.configs['%s'].lvs: at least one logical volume is required", nodeName))
			}

			for j, lv := range lvmConfig.LVs {
				if lv.Name == "" {
					errs = append(errs, fmt.Sprintf("spec.storage.lvm.configs['%s'].lvs[%d].name is required", nodeName, j))
				}
				if lv.Size == "" {
					errs = append(errs, fmt.Sprintf("spec.storage.lvm.configs['%s'].lvs[%d].size is required", nodeName, j))
				}
				if lv.MountPath == "" {
					errs = append(errs, fmt.Sprintf("spec.storage.lvm.configs['%s'].lvs[%d].mountPath is required", nodeName, j))
				}
			}
		}
	}

	// Validate NFS config
	if c.Storage.NFS.Enabled {
		if c.Storage.NFS.SharePath == "" {
			errs = append(errs, "spec.storage.nfs.sharePath is required when NFS is enabled")
		}

		if len(c.RoleGroups.NFSServer) == 0 {
			errs = append(errs, "spec.storage.nfs: NFS server node must be specified in roleGroups.nfs-server when NFS is enabled")
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}

	return nil
}

func (c *Cluster) validateRegistry() error {
	var errs []string

	// Validate Harbor config
	if c.Registry.Harbor.Enabled {
		if c.Registry.Harbor.Version == "" {
			errs = append(errs, "spec.registry.harbor.version is required when Harbor is enabled")
		}

		// Harbor requires NFS to be enabled for persistence
		if !c.Storage.NFS.Enabled {
			errs = append(errs, "spec.registry.harbor: NFS storage must be enabled for Harbor persistence")
		}

		// Check if registry nodes are specified or can be inferred
		if len(c.RoleGroups.Registry) == 0 && len(c.RoleGroups.Master) == 0 {
			errs = append(errs, "spec.registry.harbor: at least one registry node or master node is required")
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}

	return nil
}

func (c *Cluster) validateDatabase() error {
	var errs []string

	// Validate MySQL config
	if c.Database.MySQL.Enabled {
		if c.Database.MySQL.MasterPassword == "" {
			errs = append(errs, "spec.database.mysql.masterPassword is required when MySQL is enabled")
		}

		if c.Database.MySQL.ReplicationPassword == "" {
			errs = append(errs, "spec.database.mysql.replicationPassword is required when MySQL is enabled")
		}

		// MySQL requires NFS for persistence in production mode
		if !c.IsSingleNodeMode() && c.Database.MySQL.Persistence.Enabled && !c.Storage.NFS.Enabled {
			errs = append(errs, "spec.database.mysql: NFS storage must be enabled for MySQL persistence in multi-node mode")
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

	// Validate image hub config if enabled
	if c.Rainbond.ImageHub.Enable {
		if c.Rainbond.ImageHub.Domain == "" {
			errs = append(errs, "spec.rainbond.imageHub.domain is required when imageHub is enabled")
		}
		if c.Rainbond.ImageHub.Username == "" {
			errs = append(errs, "spec.rainbond.imageHub.username is required when imageHub is enabled")
		}
		if c.Rainbond.ImageHub.Password == "" {
			errs = append(errs, "spec.rainbond.imageHub.password is required when imageHub is enabled")
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}

	return nil
}
