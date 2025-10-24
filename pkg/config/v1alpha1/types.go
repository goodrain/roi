package v1alpha1

// Cluster represents the complete cluster configuration
type Cluster struct {
	Hosts       []HostConfig       `yaml:"hosts"`
	RoleGroups  RoleGroups         `yaml:"roleGroups"`
	InstallMode InstallModeConfig  `yaml:"installMode,omitempty"` // Installation mode (online/offline/auto)
	System      SystemConfig       `yaml:"system,omitempty"`
	Kubernetes  KubernetesConfig   `yaml:"kubernetes"`
	Storage     StorageConfig      `yaml:"storage,omitempty"`
	Registry    RegistryConfig     `yaml:"registry,omitempty"`
	Database    DatabaseConfig     `yaml:"database,omitempty"`
	Rainbond    RainbondConfig     `yaml:"rainbond"`
}

// HostConfig defines host information
type HostConfig struct {
	Name            string            `yaml:"name"`                      // Host name (unique identifier)
	Address         string            `yaml:"address"`                   // External IP for SSH
	InternalAddress string            `yaml:"internalAddress,omitempty"` // Internal IP for pod networking
	Port            int               `yaml:"port,omitempty"`            // SSH port (default: 22)
	User            string            `yaml:"user"`                      // SSH user
	Password        string            `yaml:"password"`                  // SSH password (required)
	Arch            string            `yaml:"arch,omitempty"`            // amd64, arm64 (default: amd64)
	Labels          map[string]string `yaml:"labels,omitempty"`          // Kubernetes node labels
}

// RoleGroups defines node role groups
type RoleGroups struct {
	Etcd      []string `yaml:"etcd,omitempty"`       // etcd nodes
	Master    []string `yaml:"master,omitempty"`     // master nodes (control-plane)
	Worker    []string `yaml:"worker,omitempty"`     // worker nodes
	Gateway   []string `yaml:"gateway,omitempty"`    // Rainbond gateway nodes
	Chaos     []string `yaml:"chaos,omitempty"`      // Rainbond chaos nodes
	NFSServer []string `yaml:"nfs-server,omitempty"` // NFS server node (only one allowed)
	Registry  []string `yaml:"registry,omitempty"`   // Harbor registry nodes
}

// InstallModeConfig defines installation mode configuration
type InstallModeConfig struct {
	OfflinePkgDir string           `yaml:"offlinePkgDir,omitempty"` // Offline package directory (default: ./)
	Mirrors      MirrorsConfig     `yaml:"mirrors,omitempty"`      // Mirror repositories for online mode
}

// MirrorsConfig defines mirror repositories for different components
type MirrorsConfig struct {
	RKE2     string `yaml:"rke2,omitempty"`     // RKE2 mirror (default: https://github.com/rancher/rke2)
	Helm     string `yaml:"helm,omitempty"`     // Helm mirror (default: https://get.helm.sh)
	Harbor   string `yaml:"harbor,omitempty"`   // Harbor Helm repo (default: https://helm.goharbor.io)
	Rainbond string `yaml:"rainbond,omitempty"` // Rainbond repo (default: registry.cn-hangzhou.aliyuncs.com/goodrain)
}

// SystemConfig defines system-level configurations
type SystemConfig struct {
	Timezone       string   `yaml:"timezone,omitempty"`       // System timezone (e.g., "Asia/Shanghai")
	NtpServers     []string `yaml:"ntpServers,omitempty"`     // NTP servers for time sync
	SkipConfigureOS bool    `yaml:"skipConfigureOS,omitempty"` // Skip OS configuration (kernel params, etc.)
}

// KubernetesConfig defines Kubernetes cluster configuration
type KubernetesConfig struct {
	Version string `yaml:"version"`               // Kubernetes version (required)
	Mirror  string `yaml:"mirror,omitempty"`      // Mirror region: cn, official (default: cn)
}

// StorageConfig defines storage configurations
type StorageConfig struct {
	LVM LVMConfig `yaml:"lvm,omitempty"`
	NFS NFSConfig `yaml:"nfs,omitempty"`
}

// LVMConfig defines LVM storage configuration
type LVMConfig struct {
	Enabled bool                     `yaml:"enabled"`
	Configs map[string]NodeLVMConfig `yaml:"configs,omitempty"` // key: node name
}

// NodeLVMConfig defines per-node LVM configuration
type NodeLVMConfig struct {
	Devices []string        `yaml:"devices"`   // Physical devices (e.g., /dev/sdb)
	VGName  string          `yaml:"vgName"`    // Volume group name
	LVs     []LogicalVolume `yaml:"lvs"`       // Logical volumes
}

// LogicalVolume defines a logical volume
type LogicalVolume struct {
	Name      string `yaml:"name"`      // LV name
	Size      string `yaml:"size"`      // Size (e.g., 50G, 100G)
	MountPath string `yaml:"mountPath"` // Mount path
}

// NFSConfig defines NFS storage configuration
type NFSConfig struct {
	Enabled      bool        `yaml:"enabled"`
	SharePath    string      `yaml:"sharePath"`              // NFS share path (e.g., /share/kubernetes)
	StorageClass NFSSCConfig `yaml:"storageClass,omitempty"`
}

// NFSSCConfig defines NFS StorageClass configuration
type NFSSCConfig struct {
	Name            string `yaml:"name"`                      // StorageClass name (default: nfs-storage)
	IsDefault       bool   `yaml:"isDefault,omitempty"`       // Set as default StorageClass
	ReclaimPolicy   string `yaml:"reclaimPolicy,omitempty"`   // Delete, Retain (default: Delete)
	ArchiveOnDelete bool   `yaml:"archiveOnDelete,omitempty"` // Archive PV on deletion
}

// RegistryConfig defines image registry configuration
type RegistryConfig struct {
	Harbor             HarborConfig `yaml:"harbor,omitempty"`
	PrivateRegistry    string       `yaml:"privateRegistry,omitempty"`    // External private registry
	InsecureRegistries []string     `yaml:"insecureRegistries,omitempty"` // Insecure registries
	Auths              map[string]RegistryAuth `yaml:"auths,omitempty"` // Registry authentication
}

// RegistryAuth defines registry authentication
type RegistryAuth struct {
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// HarborConfig defines Harbor registry configuration
type HarborConfig struct {
	Enabled   bool             `yaml:"enabled"`
	Version   string           `yaml:"version,omitempty"`   // Harbor version (default: v2.11.0)
	HelmChart HarborHelmConfig `yaml:"helmChart,omitempty"`
}

// HarborHelmConfig defines Harbor Helm chart configuration
type HarborHelmConfig struct {
	Version string                 `yaml:"version,omitempty"` // Helm chart version (default: 1.14.0)
	Values  map[string]interface{} `yaml:"values,omitempty"`  // Helm values
}

// DatabaseConfig defines database configuration
type DatabaseConfig struct {
	MySQL MySQLConfig `yaml:"mysql,omitempty"`
}

// MySQLConfig defines MySQL cluster configuration
type MySQLConfig struct {
	Enabled             bool                `yaml:"enabled"`
	MasterPassword      string              `yaml:"masterPassword,omitempty"`      // MySQL root password
	ReplicationPassword string              `yaml:"replicationPassword,omitempty"` // Replication password
	Persistence         MySQLPersistence    `yaml:"persistence,omitempty"`
}

// MySQLPersistence defines MySQL persistence configuration
type MySQLPersistence struct {
	Enabled      bool   `yaml:"enabled"`
	StorageClass string `yaml:"storageClass,omitempty"` // StorageClass name
	Size         string `yaml:"size,omitempty"`         // Storage size (e.g., 20Gi)
}

// RainbondConfig defines Rainbond configuration
type RainbondConfig struct {
	Version   string          `yaml:"version"`             // Rainbond version
	Namespace string          `yaml:"namespace,omitempty"` // Namespace (default: rbd-system)
	ImageHub  ImageHubConfig  `yaml:"imageHub,omitempty"`
	Values    map[string]interface{} `yaml:"values,omitempty"` // Additional Helm values
}

// ImageHubConfig defines image hub configuration for Rainbond
type ImageHubConfig struct {
	Enable    bool   `yaml:"enable"`              // Enable external image hub
	Domain    string `yaml:"domain,omitempty"`    // Image hub domain
	Namespace string `yaml:"namespace,omitempty"` // Image namespace
	Username  string `yaml:"username,omitempty"`  // Username
	Password  string `yaml:"password,omitempty"`  // Password
}
