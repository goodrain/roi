package mysql

// MySQL部署常量
const (
	// 默认配置
	DefaultRootPassword        = "Root123456"
	DefaultReplicationPassword = "ReplPassword123!"
	DefaultNamespace           = "rbd-system"
	DefaultReleaseName         = "mysql"
	DefaultChartVersion        = "14.0.3"
	DefaultReplicaCount        = 1

	// Helm chart 信息
	ChartName = "mysql"

	// 超时时间
	DeploymentTimeout = 10 // 10分钟

	// rbd-db service (Rainbond内置数据库)
	RbdDBService = "rbd-db"
	RbdDBPort    = 3306
)

// MySQLConfig MySQL集群配置
type MySQLConfig struct {
	// 基础配置
	Enabled             bool   `yaml:"enabled"`
	MasterPassword      string `yaml:"masterPassword"`      // root密码
	ReplicationPassword string `yaml:"replicationPassword"` // 主从复制密码
	ReplicaCount        int    `yaml:"replicaCount"`        // 副本数量(secondary节点数)

	// 持久化配置
	Persistence PersistenceConfig `yaml:"persistence"`
}

// PersistenceConfig 持久化配置
type PersistenceConfig struct {
	Enabled      bool   `yaml:"enabled"`
	StorageClass string `yaml:"storageClass"`
	Size         string `yaml:"size"`
}

// HelmValues Bitnami MySQL Helm Chart values
type HelmValues struct {
	Architecture string          `yaml:"architecture"`
	Auth         AuthConfig      `yaml:"auth"`
	Primary      ComponentConfig `yaml:"primary"`
	Secondary    SecondaryConfig `yaml:"secondary"`
}

// AuthConfig 认证配置
type AuthConfig struct {
	RootPassword        string `yaml:"rootPassword"`
	ReplicationPassword string `yaml:"replicationPassword"`
}

// ComponentConfig Primary组件配置
type ComponentConfig struct {
	Persistence PersistenceValues `yaml:"persistence"`
}

// SecondaryConfig Secondary组件配置
type SecondaryConfig struct {
	ReplicaCount int               `yaml:"replicaCount"`
	Persistence  PersistenceValues `yaml:"persistence"`
}

// PersistenceValues 持久化Values
type PersistenceValues struct {
	Enabled      bool   `yaml:"enabled"`
	StorageClass string `yaml:"storageClass,omitempty"`
	Size         string `yaml:"size,omitempty"`
}

// DeploymentStatus MySQL部署状态
type DeploymentStatus struct {
	Namespace    string
	ReleaseName  string
	ChartVersion string
	Status       string
	Message      string
	Ready        bool
	ReadyPods    int
	ExpectedPods int
	Pods         []PodStatus
}

type PodStatus struct {
	Name     string
	Status   string
	Reason   string
	Ready    bool
	Restarts int32
}
