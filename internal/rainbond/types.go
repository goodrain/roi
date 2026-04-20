package rainbond

import "github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"

// InstallConfig Rainbond安装配置
type InstallConfig struct {
	Version        string
	Namespace      string
	ChartPath      string
	ImageRegistry  string
	ImageNamespace string
	Values         map[string]interface{}
	Database       DatabaseConfig
	Storage        StorageConfig
	Gateway        GatewayConfig
	EnableHA       bool
	NodeScheduling NodeSchedulingConfig
}

// DatabaseConfig 数据库配置
type DatabaseConfig struct {
	External bool
	Host     string
	Port     int
	Username string
	Password string
	Database string
}

// StorageConfig 存储配置
type StorageConfig struct {
	StorageClass string
	NFS          NFSConfig
	LocalPath    string
}

// NFSConfig NFS配置
type NFSConfig struct {
	Enabled bool
	Server  string
	Path    string
}

// GatewayConfig 网关配置
type GatewayConfig struct {
	IngressIP string
	HTTPPort  int
	HTTPSPort int
}

// NodeSchedulingConfig 节点调度配置
type NodeSchedulingConfig struct {
	ManagementNodeSelector map[string]string
	BuilderNodeSelector    map[string]string
}

// InstallResult 安装结果
type InstallResult struct {
	Success   bool
	Message   string
	Namespace string
	Version   string
	Error     error
}

// HostInstallConfig 主机安装配置
type HostInstallConfig struct {
	Host   *v1alpha1.HostConfig
	Config *InstallConfig
}

// ChartInfo Chart信息
type ChartInfo struct {
	Path    string
	Name    string
	Version string
}

// DeploymentStatus 部署状态
type DeploymentStatus struct {
	Deployed  bool
	Namespace string
	Version   string
	Pods      []PodStatus
	Services  []ServiceStatus
	Ready     bool
	Message   string
}

// PodStatus Pod状态
type PodStatus struct {
	Name      string
	Namespace string
	Status    string
	Reason    string
	Ready     bool
	Restarts  int32
}

// ServiceStatus 服务状态
type ServiceStatus struct {
	Name      string
	Namespace string
	Type      string
	ClusterIP string
	Ports     []int32
}

// Constants
const (
	DefaultNamespace      = "rbd-system"
	DefaultReleaseName    = "rainbond"
	DefaultChartName      = "rainbond"
	DefaultChartPath      = "./offline-packages/rainbond.tgz"
	DefaultVersion        = "6.3.4"
	DefaultImageRegistry  = "registry.cn-hangzhou.aliyuncs.com"
	DefaultImageNamespace = "goodrain"

	// Timeouts
	InstallTimeout = 1800 // 30分钟
	CheckTimeout   = 300  // 5分钟
)

// Component names
const (
	ComponentAPIServer = "rbd-api"
	ComponentApp       = "rbd-app-ui"
	ComponentChaos     = "rbd-chaos"
	ComponentEventLog  = "rbd-eventlog"
	ComponentGateway   = "rbd-gateway"
	ComponentHub       = "rbd-hub"
	ComponentMonitor   = "rbd-monitor"
	ComponentMQ        = "rbd-mq"
	ComponentWebcli    = "rbd-webcli"
	ComponentWorker    = "rbd-worker"
)
