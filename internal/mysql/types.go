package mysql

// MySQL部署常量
const (
	// 默认配置
	DefaultRootPassword = "Root123456"
	DefaultReplUser     = "repl_user"
	DefaultReplPassword = "repl_password"
	DefaultDataPath     = "/opt/rainbond/mysql"
	DefaultNamespace    = "rbd-system"

	// 组件名称
	MasterServiceName   = "mysql-master"
	SlaveServiceName    = "mysql-slave"
	MasterStatefulSet   = "mysql-master"
	SlaveStatefulSet    = "mysql-slave"
	InitJobName         = "mysql-init-databases"

	// 镜像
	MySQLImage = "registry.cn-hangzhou.aliyuncs.com/goodrain/mysql:8.0.34-bitnami"

	// 端口
	MySQLPort = 3306

	// 超时时间(秒)
	DeploymentTimeout = 600 // 10分钟
	InitTimeout       = 300 // 5分钟
)

// MySQLConfig MySQL集群配置
type MySQLConfig struct {
	// 基础配置
	Enabled      bool   `yaml:"enabled"`
	RootPassword string `yaml:"rootPassword"`
	ReplUser     string `yaml:"replUser"`
	ReplPassword string `yaml:"replPassword"`
	DataPath     string `yaml:"dataPath"`
	Namespace    string `yaml:"namespace"`

	// 节点配置
	MasterNode string `yaml:"masterNode"` // Master节点名称
	SlaveNode  string `yaml:"slaveNode"`  // Slave节点名称(可选)

	// 资源配置
	Resources ResourceRequirements `yaml:"resources,omitempty"`
}

// ResourceRequirements 资源需求
type ResourceRequirements struct {
	Requests ResourceList `yaml:"requests,omitempty"`
	Limits   ResourceList `yaml:"limits,omitempty"`
}

// ResourceList 资源列表
type ResourceList struct {
	CPU    string `yaml:"cpu,omitempty"`
	Memory string `yaml:"memory,omitempty"`
}

// DeploymentStatus MySQL部署状态
type DeploymentStatus struct {
	Namespace string
	Master    ComponentStatus
	Slave     ComponentStatus
	Databases []DatabaseInfo
	Message   string
}

// ComponentStatus 组件状态
type ComponentStatus struct {
	Deployed bool
	Ready    bool
	PodName  string
	NodeName string
	Phase    string
	Message  string
}

// DatabaseInfo 数据库信息
type DatabaseInfo struct {
	Name      string
	Charset   string
	Collation string
	Tables    int
}

// DeploymentOptions 部署选项
type DeploymentOptions struct {
	SkipMaster bool // 跳过Master部署
	SkipSlave  bool // 跳过Slave部署
	SkipInit   bool // 跳过数据库初始化
	Force      bool // 强制重新部署
}
