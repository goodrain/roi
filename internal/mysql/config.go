package mysql

import (
	"bytes"
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/internal/mysql/templates"
)

// MasterDeploymentParams Master部署参数
type MasterDeploymentParams struct {
	Namespace       string
	ServiceName     string
	StatefulSetName string
	NodeName        string
	Image           string
	Port            int
	RootPassword    string
	ReplUser        string
	ReplPassword    string
	DataPath        string
	Resources       ResourceRequirements
}

// SlaveDeploymentParams Slave部署参数
type SlaveDeploymentParams struct {
	Namespace       string
	ServiceName     string
	StatefulSetName string
	NodeName        string
	MasterHost      string
	Image           string
	Port            int
	RootPassword    string
	ReplUser        string
	ReplPassword    string
	DataPath        string
	Resources       ResourceRequirements
}

// InitJobParams 初始化Job参数
type InitJobParams struct {
	JobName      string
	Namespace    string
	Image        string
	MasterHost   string
	SlaveHost    string
	SlaveEnabled bool
	RootPassword string
}

// GenerateMasterManifest 生成Master部署清单
func GenerateMasterManifest(params MasterDeploymentParams) (string, error) {
	// 设置默认资源
	if params.Resources.Requests.Memory == "" {
		params.Resources.Requests.Memory = "1Gi"
	}
	if params.Resources.Requests.CPU == "" {
		params.Resources.Requests.CPU = "500m"
	}
	if params.Resources.Limits.Memory == "" {
		params.Resources.Limits.Memory = "2Gi"
	}
	if params.Resources.Limits.CPU == "" {
		params.Resources.Limits.CPU = "1000m"
	}

	var buf bytes.Buffer
	if err := templates.MasterTemplate.Execute(&buf, params); err != nil {
		return "", fmt.Errorf("failed to execute master template: %w", err)
	}
	return buf.String(), nil
}

// GenerateSlaveManifest 生成Slave部署清单
func GenerateSlaveManifest(params SlaveDeploymentParams) (string, error) {
	// 设置默认资源
	if params.Resources.Requests.Memory == "" {
		params.Resources.Requests.Memory = "1Gi"
	}
	if params.Resources.Requests.CPU == "" {
		params.Resources.Requests.CPU = "500m"
	}
	if params.Resources.Limits.Memory == "" {
		params.Resources.Limits.Memory = "2Gi"
	}
	if params.Resources.Limits.CPU == "" {
		params.Resources.Limits.CPU = "1000m"
	}

	var buf bytes.Buffer
	if err := templates.SlaveTemplate.Execute(&buf, params); err != nil {
		return "", fmt.Errorf("failed to execute slave template: %w", err)
	}
	return buf.String(), nil
}

// GenerateInitJobManifest 生成初始化Job清单
func GenerateInitJobManifest(params InitJobParams) (string, error) {
	var buf bytes.Buffer
	if err := templates.InitTemplate.Execute(&buf, params); err != nil {
		return "", fmt.Errorf("failed to execute init template: %w", err)
	}
	return buf.String(), nil
}

// NewDefaultMySQLConfig 创建默认MySQL配置
func NewDefaultMySQLConfig() *MySQLConfig {
	return &MySQLConfig{
		Enabled:      true,
		RootPassword: DefaultRootPassword,
		ReplUser:     DefaultReplUser,
		ReplPassword: DefaultReplPassword,
		DataPath:     DefaultDataPath,
		Namespace:    DefaultNamespace,
		Resources: ResourceRequirements{
			Requests: ResourceList{
				Memory: "1Gi",
				CPU:    "500m",
			},
			Limits: ResourceList{
				Memory: "2Gi",
				CPU:    "1000m",
			},
		},
	}
}

// Validate 验证配置
func (c *MySQLConfig) Validate() error {
	if !c.Enabled {
		return nil
	}

	if c.RootPassword == "" {
		return fmt.Errorf("root password cannot be empty")
	}

	if c.MasterNode == "" {
		return fmt.Errorf("master node must be specified")
	}

	if c.DataPath == "" {
		c.DataPath = DefaultDataPath
	}

	if c.Namespace == "" {
		c.Namespace = DefaultNamespace
	}

	return nil
}

// SetDefaults 设置默认值
func (c *MySQLConfig) SetDefaults() {
	if c.RootPassword == "" {
		c.RootPassword = DefaultRootPassword
	}
	if c.ReplUser == "" {
		c.ReplUser = DefaultReplUser
	}
	if c.ReplPassword == "" {
		c.ReplPassword = DefaultReplPassword
	}
	if c.DataPath == "" {
		c.DataPath = DefaultDataPath
	}
	if c.Namespace == "" {
		c.Namespace = DefaultNamespace
	}

	// 设置默认资源
	if c.Resources.Requests.Memory == "" {
		c.Resources.Requests.Memory = "1Gi"
	}
	if c.Resources.Requests.CPU == "" {
		c.Resources.Requests.CPU = "500m"
	}
	if c.Resources.Limits.Memory == "" {
		c.Resources.Limits.Memory = "2Gi"
	}
	if c.Resources.Limits.CPU == "" {
		c.Resources.Limits.CPU = "1000m"
	}
}
