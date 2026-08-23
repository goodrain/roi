package rke2

import "time"

// Constants for RKE2
const (
	RKE2DefaultToken = "9L1wA2hTP3DmqYf3eDSeWB4J"

	// Directories
	RKE2ConfigDir       = "/etc/rancher/rke2"
	RKE2ConfigDropinDir = "/etc/rancher/rke2/config.yaml.d"
	RKE2DataDir         = "/var/lib/rancher/rke2"
	RKE2BinDir          = "/var/lib/rancher/rke2/bin"
	RKE2KubectlBinary   = "/var/lib/rancher/rke2/bin/kubectl"
	RKE2AgentImagesDir  = "/var/lib/rancher/rke2/agent/images"
	RKE2ManifestsDir    = "/var/lib/rancher/rke2/server/manifests"
	SystemKubectlBinary = "/usr/local/bin/kubectl"

	// Files
	RKE2ConfigFile         = "/etc/rancher/rke2/config.yaml"
	RKE2RainbondConfigFile = "/etc/rancher/rke2/config.yaml.d/00-rbd.yaml"
	RKE2CalicoConfigFile   = "/var/lib/rancher/rke2/server/manifests/rke2-calico-config.yaml"
	RKE2TokenFile          = "/var/lib/rancher/rke2/server/token"
	RKE2KubeconfigFile     = "/etc/rancher/rke2/rke2.yaml"

	// Services
	RKE2ServerService = "rke2-server"
	RKE2AgentService  = "rke2-agent"

	// Binary download - Official sources
	RKE2BinaryURLOfficial     = "https://github.com/rancher/rke2/releases/download"
	RKE2InstallScriptOfficial = "https://get.rke2.io"

	// Binary download - China mirror
	RKE2BinaryURLCN     = "https://pkg.rainbond.com/rke2/releases/download"
	RKE2InstallScriptCN = "https://pkg.rainbond.com/rke2/rke2-install.sh"

	// Timeouts
	RKE2StartTimeout = 5 * time.Minute
	RKE2ReadyTimeout = 10 * time.Minute
)

// Binary represents RKE2 binary file information
type Binary struct {
	Version   string
	Arch      string
	URL       string
	LocalPath string
	SHA256    string
	Size      int64
}

// ClusterStatus represents the status of RKE2 cluster
type ClusterStatus struct {
	Host       string
	IP         string
	Installed  bool
	Version    string
	Role       string // server or agent
	Running    bool
	NodesCount int
	NodesReady int
	Message    string
}

// ServerConfig represents RKE2 server configuration
type ServerConfig struct {
	Token   string
	Server  string // Server URL to join (for additional server nodes)
	TLSSans []string
	CNI     string

	Snapshotter      string
	EmbeddedRegistry bool
	RuntimeImage     string

	// Node configuration
	NodeName       string // Node name (hostname)
	NodeIP         string // Node internal IP
	NodeExternalIP string // Node external IP

	// Disable specific components based on node role
	DisableAPIServer         bool
	DisableControllerManager bool
	DisableScheduler         bool
	DisableEtcd              bool

	// Node taints
	NodeTaints []string // Node taints to prevent user pods from scheduling
}

// AgentConfig represents RKE2 agent configuration
type AgentConfig struct {
	Server           string
	Token            string
	Snapshotter      string
	EmbeddedRegistry bool
	NodeLabels       []string
	NodeTaints       []string

	// Node configuration
	NodeName       string // Node name (hostname)
	NodeIP         string // Node internal IP
	NodeExternalIP string // Node external IP
}

// RegistryConfig represents private registry configuration
type RegistryConfig struct {
	Mirrors map[string]Mirror
	Configs map[string]Config
}

// Mirror represents registry mirror configuration
type Mirror struct {
	Endpoint []string
}

// Config represents registry authentication configuration
type Config struct {
	Auth *AuthConfig
	TLS  *TLSConfig
}

// AuthConfig represents registry authentication
type AuthConfig struct {
	Username string
	Password string
	Auth     string
}

// TLSConfig represents registry TLS configuration
type TLSConfig struct {
	CertFile           string
	KeyFile            string
	CAFile             string
	InsecureSkipVerify bool
}
