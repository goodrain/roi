package v1alpha1

// Cluster represents the complete cluster configuration
type Cluster struct {
	Hosts       []HostConfig      `yaml:"hosts"`
	RoleGroups  RoleGroups        `yaml:"roleGroups"`
	InstallMode InstallModeConfig `yaml:"installMode,omitempty"` // Installation mode (online/offline/auto)
	Kubernetes  KubernetesConfig  `yaml:"kubernetes,omitempty"`  // Kubernetes config (optional, uses defaults if not specified)
	Storage     StorageConfig     `yaml:"storage,omitempty"`
	Registry    RegistryConfig    `yaml:"registry,omitempty"`
	Database    DatabaseConfig    `yaml:"database,omitempty"`
	Rainbond    RainbondConfig    `yaml:"rainbond"`
}

// HostConfig defines host information
type HostConfig struct {
	Name            string `yaml:"name"`                      // Host name (unique identifier)
	Address         string `yaml:"address"`                   // External IP for SSH
	InternalAddress string `yaml:"internalAddress,omitempty"` // Internal IP for pod networking
	Port            int    `yaml:"port,omitempty"`            // SSH port (default: 22)
	User            string `yaml:"user"`                      // SSH user
	Password        string `yaml:"password"`                  // SSH password (required)
	Arch            string `yaml:"arch,omitempty"`            // amd64, arm64 (default: amd64)
}

// RoleGroups defines node role groups
type RoleGroups struct {
	Etcd       []string `yaml:"etcd,omitempty"`        // etcd nodes
	Master     []string `yaml:"master,omitempty"`      // master nodes (control-plane)
	Worker     []string `yaml:"worker,omitempty"`      // worker nodes
	NFSServer  []string `yaml:"nfs-server,omitempty"`  // NFS server node (only one allowed)
	RbdGateway []string `yaml:"rbd-gateway,omitempty"` // Rainbond gateway nodes
	RbdChaos   []string `yaml:"rbd-chaos,omitempty"`   // Rainbond chaos nodes
	Registry   []string `yaml:"registry,omitempty"`    // Harbor registry nodes
}

// InstallModeConfig defines installation mode configuration
type InstallModeConfig struct {
	OfflinePkgDir string        `yaml:"offlinePkgDir,omitempty"` // Offline package directory (default: ./)
	Mirrors       MirrorsConfig `yaml:"mirrors,omitempty"`       // Mirror repositories for online mode
}

// MirrorsConfig defines mirror repositories for different components
type MirrorsConfig struct {
	RKE2     string `yaml:"rke2,omitempty"`     // RKE2 mirror (default: https://github.com/rancher/rke2)
	Helm     string `yaml:"helm,omitempty"`     // Helm mirror (default: https://get.helm.sh)
	Harbor   string `yaml:"harbor,omitempty"`   // Harbor Helm repo (default: https://helm.goharbor.io)
	Rainbond string `yaml:"rainbond,omitempty"` // Rainbond repo (default: registry.cn-hangzhou.aliyuncs.com/goodrain)
}

// KubernetesConfig defines Kubernetes cluster configuration
type KubernetesConfig struct {
	Version string `yaml:"version"`          // Kubernetes version (required)
	Mirror  string `yaml:"mirror,omitempty"` // Mirror region: cn, official (default: cn)
}

// StorageConfig defines storage configurations
type StorageConfig struct {
	Offline              StorageOfflineConfig       `yaml:"offline,omitempty"` // Offline repository configuration (shared by LVM and NFS)
	LVM                  LVMConfig                  `yaml:"lvm,omitempty"`
	NFS                  NFSConfig                  `yaml:"nfs,omitempty"`
	ExistingStorageClass ExistingStorageClassConfig `yaml:"existingStorageClass,omitempty"`
}

// StorageOfflineConfig defines offline repository configuration
// Used by both LVM and NFS components for package installation
type StorageOfflineConfig struct {
	// ISO file path on remote host (absolute path)
	// Empty: online mode, Non-empty: offline mode
	ISOPath string `yaml:"isoPath,omitempty"`

	// Different ISOs for different OS types
	// System auto-selects based on detected OS (ubuntu/centos/debian)
	ISOPaths map[string]string `yaml:"isoPaths,omitempty"`

	// ISO mount directory (default: /tmp/roi-repository)
	MountDir string `yaml:"mountDir,omitempty"`
}

// IsOfflineMode returns true if offline mode is configured
func (c *StorageOfflineConfig) IsOfflineMode() bool {
	return c.ISOPath != "" || len(c.ISOPaths) > 0
}

// LVMConfig defines LVM storage configuration (simplified auto-config)
type LVMConfig struct {
	Enabled            bool                `yaml:"enabled"`
	NodeDevices        map[string][]string `yaml:"nodeDevices,omitempty"`        // Per-node device configuration (node name -> devices), empty for auto-scan
	RKE2Percentage     int                 `yaml:"rke2Percentage,omitempty"`     // Percentage for RKE2 (default: 70)
	RainbondPercentage int                 `yaml:"rainbondPercentage,omitempty"` // Percentage for Rainbond (default: 30)
	RKE2Size           string              `yaml:"rke2Size,omitempty"`           // Fixed size for RKE2 (e.g., "100G", overrides percentage)
	RainbondSize       string              `yaml:"rainbondSize,omitempty"`       // Fixed size for Rainbond (e.g., "200G", overrides percentage)
}

// NFSConfig defines NFS storage configuration
type NFSConfig struct {
	Enabled      bool        `yaml:"enabled"`
	Server       string      `yaml:"server,omitempty"` // External NFS server IP (leave empty to use internal nfs-server node from roleGroups)
	SharePath    string      `yaml:"sharePath"`        // NFS share path (e.g., /share/kubernetes)
	StorageClass NFSSCConfig `yaml:"storageClass,omitempty"`
}

// IsExternalNFS returns true if an external NFS server is configured
func (n *NFSConfig) IsExternalNFS() bool {
	return n.Server != ""
}

// NFSSCConfig defines NFS StorageClass configuration
type NFSSCConfig struct {
	Enabled bool `yaml:"enabled"` // Enable StorageClass creation (default: true)
}

// ExistingStorageClassConfig defines an existing cluster StorageClass to reuse.
type ExistingStorageClassConfig struct {
	Enabled bool   `yaml:"enabled"`
	Name    string `yaml:"name,omitempty"`
}

// RegistryConfig defines image registry configuration
type RegistryConfig struct {
	Harbor             HarborConfig            `yaml:"harbor,omitempty"`
	External           ExternalRegistryConfig  `yaml:"external,omitempty"`
	PrivateRegistry    string                  `yaml:"privateRegistry,omitempty"`    // External private registry
	InsecureRegistries []string                `yaml:"insecureRegistries,omitempty"` // Insecure registries
	Auths              map[string]RegistryAuth `yaml:"auths,omitempty"`              // Registry authentication
}

// RegistryAuth defines registry authentication
type RegistryAuth struct {
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// HarborConfig defines Harbor registry configuration
// Harbor is deployed using Docker Compose on dedicated registry nodes
type HarborConfig struct {
	Enabled       bool   `yaml:"enabled"`
	Version       string `yaml:"version,omitempty"`       // Harbor version (default: v2.11.0)
	Protocol      string `yaml:"protocol,omitempty"`      // Protocol: http or https (default: http)
	Domain        string `yaml:"domain,omitempty"`        // Custom domain (optional, default: registry node IP)
	AdminPassword string `yaml:"adminPassword,omitempty"` // Harbor admin password (default: Harbor12345)
	DataDir       string `yaml:"dataDir,omitempty"`       // Harbor data directory (default: /mnt/registry)

	// DEPRECATED: HelmChart is kept for backward compatibility but not used for Docker Compose deployment
	HelmChart HarborHelmConfig `yaml:"helmChart,omitempty"`
}

// HarborHelmConfig defines Harbor Helm chart configuration (DEPRECATED)
// This is kept for backward compatibility with old configurations
type HarborHelmConfig struct {
	Version string                 `yaml:"version,omitempty"` // Helm chart version (deprecated)
	Values  map[string]interface{} `yaml:"values,omitempty"`  // Helm values (deprecated)
}

// ExternalRegistryConfig defines an external image registry for Rainbond imageHub.
type ExternalRegistryConfig struct {
	Enabled   bool   `yaml:"enabled"`
	Domain    string `yaml:"domain,omitempty"`
	Namespace string `yaml:"namespace,omitempty"`
	Username  string `yaml:"username,omitempty"`
	Password  string `yaml:"password,omitempty"`
}

// DatabaseConfig defines database configuration
type DatabaseConfig struct {
	MySQL  MySQLConfig          `yaml:"mysql,omitempty"`
	Custom CustomDatabaseConfig `yaml:"custom,omitempty"` // Custom external database configuration
}

// CustomDatabaseConfig defines custom external database configuration
type CustomDatabaseConfig struct {
	Enabled bool               `yaml:"enabled"`           // Enable custom external database
	Console DBConnectionConfig `yaml:"console,omitempty"` // Console database (UI)
	Region  DBConnectionConfig `yaml:"region,omitempty"`  // Region database
}

// DBConnectionConfig defines database connection configuration
type DBConnectionConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port,omitempty"` // Default: 3306
	Database string `yaml:"database"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// MySQLConfig defines MySQL cluster configuration
type MySQLConfig struct {
	Enabled             bool             `yaml:"enabled"`
	MasterPassword      string           `yaml:"masterPassword,omitempty"`      // MySQL root password
	ReplicationPassword string           `yaml:"replicationPassword,omitempty"` // Replication password
	ReplicaCount        int              `yaml:"replicaCount,omitempty"`        // Number of secondary replicas (default: 1)
	Persistence         MySQLPersistence `yaml:"persistence,omitempty"`
}

// MySQLPersistence defines MySQL persistence configuration
type MySQLPersistence struct {
	Enabled      *bool  `yaml:"enabled,omitempty"`      // Use pointer to distinguish between unset and false
	StorageClass string `yaml:"storageClass,omitempty"` // StorageClass name
	Size         string `yaml:"size,omitempty"`         // Storage size (e.g., 20Gi)
}

// RainbondConfig defines Rainbond configuration
type RainbondConfig struct {
	Version string                 `yaml:"version"`          // Rainbond version (required)
	Values  map[string]interface{} `yaml:"values,omitempty"` // Additional Helm values
}
