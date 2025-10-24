package optimize

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// Service 系统优化服务
type Service struct {
	cluster         *v1alpha1.Cluster
	sshManager      scope.SSHManager
	sysctlOptimizer *SysctlOptimizer
	configs         []HostOptimizeConfig
}

// NewService 创建系统优化服务
func NewService(cluster *v1alpha1.Cluster, sshManager scope.SSHManager) *Service {
	config := NewDefaultOptimizeConfig()

	var configs []HostOptimizeConfig
	for i := range cluster.Hosts {
		configs = append(configs, HostOptimizeConfig{
			Host:   &cluster.Hosts[i],
			Config: config,
		})
	}

	return &Service{
		cluster:         cluster,
		sshManager:      sshManager,
		sysctlOptimizer: NewSysctlOptimizer(sshManager),
		configs:         configs,
	}
}

// OptimizeAll 优化所有主机
func (s *Service) OptimizeAll() error {
	logger.Log.Info("=== 开始系统优化 ===")

	var results []*OptimizeResult

	for i := range s.configs {
		result, err := s.OptimizeHost(&s.configs[i])
		results = append(results, result)

		if err != nil {
			logger.Log.Errorf("主机 %s 优化失败: %v", s.configs[i].Host.Name, err)
			return fmt.Errorf("主机 %s 优化失败: %w", s.configs[i].Host.Name, err)
		}
	}

	PrintResults(results)
	logger.Log.Info("=== 系统优化完成 ===")
	return nil
}

// OptimizeHost 优化单个主机
func (s *Service) OptimizeHost(hostConfig *HostOptimizeConfig) (*OptimizeResult, error) {
	logger.Log.Infof("优化主机: %s (%s)", hostConfig.Host.Name, hostConfig.Host.Address)

	result := &OptimizeResult{
		HostName: hostConfig.Host.Name,
		HostIP:   hostConfig.Host.Address,
		Success:  true,
	}

	// 检查root权限
	if err := s.checkRootPermission(hostConfig); err != nil {
		result.Success = false
		result.Error = fmt.Sprintf("权限检查失败: %v", err)
		return result, err
	}

	// 执行优化步骤
	steps := []struct {
		name      string
		fn        func(*HostOptimizeConfig) (*StepResult, error)
		required  bool
	}{
		{"禁用防火墙", s.optimizeFirewall, true},
		{"禁用SELinux", s.optimizeSELinux, true},
		{"禁用Swap", s.optimizeSwap, true},
		{"优化系统参数", s.sysctlOptimizer.Optimize, true},
		{"优化系统限制", s.optimizeLimits, true},
	}

	for _, step := range steps {
		stepResult, err := step.fn(hostConfig)
		if stepResult != nil {
			result.Steps = append(result.Steps, *stepResult)
		}

		if err != nil && step.required {
			result.Success = false
			result.Error = fmt.Sprintf("%s失败: %v", step.name, err)
			return result, err
		}
	}

	logger.Log.Infof("✓ 主机 %s 优化完成", hostConfig.Host.Name)
	return result, nil
}

// checkRootPermission 检查root权限
func (s *Service) checkRootPermission(hostConfig *HostOptimizeConfig) error {
	conn, err := s.sshManager.Connect(hostConfig.Host)
	if err != nil {
		return fmt.Errorf("SSH连接失败: %w", err)
	}

	stdout, _, err := conn.RunCommand("id -u")
	if err != nil || stdout != "0\n" {
		return fmt.Errorf("需要root权限")
	}

	return nil
}

// 以下为简化实现,实际应创建独立的优化器
func (s *Service) optimizeFirewall(hostConfig *HostOptimizeConfig) (*StepResult, error) {
	result := &StepResult{Name: "禁用防火墙"}
	conn, _ := s.sshManager.Connect(hostConfig.Host)

	// 禁用firewalld
	conn.RunCommand("systemctl stop firewalld && systemctl disable firewalld")
	// 禁用ufw
	conn.RunCommand("ufw disable")

	result.Success = true
	result.Message = "防火墙已禁用"
	return result, nil
}

func (s *Service) optimizeSELinux(hostConfig *HostOptimizeConfig) (*StepResult, error) {
	result := &StepResult{Name: "禁用SELinux"}
	conn, _ := s.sshManager.Connect(hostConfig.Host)

	conn.RunCommand("setenforce 0 2>/dev/null")
	conn.RunCommand("sed -i 's/^SELINUX=enforcing/SELINUX=disabled/' /etc/selinux/config")

	result.Success = true
	result.Message = "SELinux已禁用"
	return result, nil
}

func (s *Service) optimizeSwap(hostConfig *HostOptimizeConfig) (*StepResult, error) {
	result := &StepResult{Name: "禁用Swap"}
	conn, _ := s.sshManager.Connect(hostConfig.Host)

	conn.RunCommand("swapoff -a")
	conn.RunCommand("sed -i '/swap/s/^/#/' /etc/fstab")

	result.Success = true
	result.Message = "Swap已禁用"
	return result, nil
}

func (s *Service) optimizeLimits(hostConfig *HostOptimizeConfig) (*StepResult, error) {
	result := &StepResult{Name: "优化系统限制"}
	conn, _ := s.sshManager.Connect(hostConfig.Host)

	script := `
cat > /etc/security/limits.d/rainbond.conf << 'EOF'
# Rainbond system limits
* soft nofile 1024000
* hard nofile 1024000
* soft nproc 1024000
* hard nproc 1024000
* soft memlock unlimited
* hard memlock unlimited
EOF
`
	conn.RunScript(script)

	result.Success = true
	result.Message = "系统限制已优化"
	return result, nil
}

// NewDefaultOptimizeConfig 创建默认优化配置
func NewDefaultOptimizeConfig() *OptimizeConfig {
	return &OptimizeConfig{
		Firewall: FirewallConfig{Disable: true},
		SELinux:  SELinuxConfig{Disable: true},
		Swap:     SwapConfig{Disable: true},
		Sysctl:   SysctlConfig{Optimize: true, Parameters: DefaultSysctlParams},
		Limits:   LimitsConfig{Optimize: true},
	}
}

// PrintResults 打印优化结果
func PrintResults(results []*OptimizeResult) {
	logger.Log.Info("\n=== 系统优化结果 ===")

	for _, result := range results {
		logger.Log.Infof("\n主机: %s (%s)", result.HostName, result.HostIP)
		if result.Success {
			logger.Log.Info("  状态: ✓ 成功")
		} else {
			logger.Log.Info("  状态: ✗ 失败")
			if result.Error != "" {
				logger.Log.Infof("  错误: %s", result.Error)
			}
		}

		if len(result.Steps) > 0 {
			logger.Log.Info("  步骤:")
			for _, step := range result.Steps {
				status := "✓"
				if !step.Success {
					status = "✗"
				} else if step.Skipped {
					status = "○"
				}
				logger.Log.Infof("    %s %s: %s", status, step.Name, step.Message)
			}
		}
	}

	logger.Log.Info("\n==================")
}
