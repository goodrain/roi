package optimize

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const optimizeLimitsScript = `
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

const optimizeNetworkManagerRKE2CanalScript = `
if systemctl cat NetworkManager.service >/dev/null 2>&1 || [ -d /etc/NetworkManager ]; then
  mkdir -p /etc/NetworkManager/conf.d
  cat > /etc/NetworkManager/conf.d/rke2-canal.conf << 'EOF'
[keyfile]
unmanaged-devices=interface-name:flannel*;interface-name:cali*;interface-name:tunl*;interface-name:vxlan.calico;interface-name:vxlan-v6.calico;interface-name:wireguard.cali;interface-name:wg-v6.cali
EOF

  for unit in nm-cloud-setup.service nm-cloud-setup.timer; do
    if systemctl cat "$unit" >/dev/null 2>&1; then
      systemctl stop "$unit" 2>/dev/null || true
      systemctl disable "$unit" 2>/dev/null || true
    fi
  done

  systemctl reload NetworkManager 2>/dev/null || true
fi
`

// Service 系统优化服务
type Service struct {
	cluster         *v1alpha1.Cluster
	sshManager      scope.SSHManager
	sysctlOptimizer *SysctlOptimizer
	configs         []HostOptimizeConfig
	manageAppArmor  bool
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
		manageAppArmor:  true,
	}
}

// SetManageAppArmor toggles whether AppArmor RKE2 compatibility remediation runs.
func (s *Service) SetManageAppArmor(enabled bool) {
	if s != nil {
		s.manageAppArmor = enabled
	}
}

// OptimizeAll optimizes all hosts
func (s *Service) OptimizeAll() error {
	var results []*OptimizeResult

	for i := range s.configs {
		logger.Log.Step("Optimizing %s...", s.configs[i].Host.Name)

		result, err := s.OptimizeHost(&s.configs[i])
		results = append(results, result)

		if err != nil {
			logger.Log.Failure("Failed to optimize %s", s.configs[i].Host.Name)
			return fmt.Errorf("failed to optimize host %s: %w", s.configs[i].Host.Name, err)
		}
	}

	PrintResults(results)
	return nil
}

// PrepareRemediateAll applies only the remediation steps supported by prepare.
func (s *Service) PrepareRemediateAll() error {
	_, err := s.PrepareRemediateAllWithResults()
	return err
}

// PrepareRemediateAllWithResults applies prepare remediation steps and returns
// per-host step results so callers know which steps actually applied vs skipped.
func (s *Service) PrepareRemediateAllWithResults() ([]*OptimizeResult, error) {
	results := make([]*OptimizeResult, 0, len(s.configs))
	for i := range s.configs {
		result, err := s.prepareRemediateHost(&s.configs[i])
		results = append(results, result)
		if err != nil {
			return results, fmt.Errorf("failed to remediate host %s: %w", s.configs[i].Host.Name, err)
		}
	}
	return results, nil
}

// OptimizeHost optimizes a single host
func (s *Service) OptimizeHost(hostConfig *HostOptimizeConfig) (*OptimizeResult, error) {
	result := &OptimizeResult{
		HostName: hostConfig.Host.Name,
		HostIP:   hostConfig.Host.Address,
		Success:  true,
	}

	// Check root permission
	if err := s.checkRootPermission(hostConfig); err != nil {
		result.Success = false
		result.Error = fmt.Sprintf("permission check failed: %v", err)
		return result, err
	}

	// Execute optimization steps
	steps := []struct {
		name     string
		fn       func(*HostOptimizeConfig) (*StepResult, error)
		required bool
	}{
		{"Disable Firewall", s.optimizeFirewall, true},
		{"Disable SELinux", s.optimizeSELinux, true},
		{"Disable Swap", s.optimizeSwap, true},
		{"Optimize Sysctl", s.sysctlOptimizer.Optimize, true},
		{"Optimize Limits", s.optimizeLimits, true},
		{"Configure NetworkManager", s.configureNetworkManagerForRKE2Canal, true},
		{"Configure AppArmor", s.configureAppArmorForRKE2, true},
	}

	for _, step := range steps {
		stepResult, err := step.fn(hostConfig)
		if stepResult != nil {
			result.Steps = append(result.Steps, *stepResult)
		}

		if err != nil && step.required {
			result.Success = false
			result.Error = fmt.Sprintf("%s failed: %v", step.name, err)
			return result, err
		}
	}

	return result, nil
}

func (s *Service) prepareRemediateHost(hostConfig *HostOptimizeConfig) (*OptimizeResult, error) {
	result := &OptimizeResult{
		HostName: hostConfig.Host.Name,
		HostIP:   hostConfig.Host.Address,
		Success:  true,
	}

	if err := s.checkRootPermission(hostConfig); err != nil {
		result.Success = false
		result.Error = fmt.Sprintf("permission check failed: %v", err)
		return result, err
	}

	steps := []struct {
		name     string
		fn       func(*HostOptimizeConfig) (*StepResult, error)
		required bool
	}{
		{"Disable Firewall", s.optimizeFirewall, true},
		{"Disable SELinux", s.optimizeSELinux, true},
		{"Disable Swap", s.optimizeSwap, true},
		{"Optimize Sysctl", s.sysctlOptimizer.Optimize, true},
		{"Optimize Limits", s.optimizeLimits, true},
		{"Configure NetworkManager", s.configureNetworkManagerForRKE2Canal, true},
		{"Configure AppArmor", s.configureAppArmorForRKE2, true},
	}

	for _, step := range steps {
		stepResult, err := step.fn(hostConfig)
		if stepResult != nil {
			result.Steps = append(result.Steps, *stepResult)
		}

		if err != nil && step.required {
			result.Success = false
			result.Error = fmt.Sprintf("%s failed: %v", step.name, err)
			return result, err
		}
	}

	return result, nil
}

// checkRootPermission checks root permission
func (s *Service) checkRootPermission(hostConfig *HostOptimizeConfig) error {
	conn, err := s.sshManager.Connect(hostConfig.Host)
	if err != nil {
		return fmt.Errorf("SSH connection failed: %w", err)
	}

	stdout, _, err := conn.RunCommand("id -u")
	if err != nil || stdout != "0\n" {
		return fmt.Errorf("root permission required")
	}

	return nil
}

func (s *Service) optimizeFirewall(hostConfig *HostOptimizeConfig) (*StepResult, error) {
	result := &StepResult{Name: "Disable Firewall"}
	conn, _ := s.sshManager.Connect(hostConfig.Host)

	// Disable firewalld
	conn.RunCommand("systemctl stop firewalld && systemctl disable firewalld 2>/dev/null")
	// Disable ufw
	conn.RunCommand("ufw disable 2>/dev/null")

	result.Success = true
	result.Message = "Firewall disabled"
	return result, nil
}

func (s *Service) optimizeSELinux(hostConfig *HostOptimizeConfig) (*StepResult, error) {
	result := &StepResult{Name: "Disable SELinux"}
	conn, _ := s.sshManager.Connect(hostConfig.Host)

	conn.RunCommand("setenforce 0 2>/dev/null")
	conn.RunCommand("sed -i 's/^SELINUX=enforcing/SELINUX=disabled/' /etc/selinux/config 2>/dev/null")

	result.Success = true
	result.Message = "SELinux disabled"
	return result, nil
}

func (s *Service) optimizeSwap(hostConfig *HostOptimizeConfig) (*StepResult, error) {
	result := &StepResult{Name: "Disable Swap"}
	conn, _ := s.sshManager.Connect(hostConfig.Host)

	conn.RunCommand("swapoff -a")
	conn.RunCommand("sed -i '/swap/s/^/#/' /etc/fstab")

	result.Success = true
	result.Message = "Swap disabled"
	return result, nil
}

func (s *Service) optimizeLimits(hostConfig *HostOptimizeConfig) (*StepResult, error) {
	result := &StepResult{Name: "Optimize Limits"}
	conn, _ := s.sshManager.Connect(hostConfig.Host)

	conn.RunScript(optimizeLimitsScript)

	result.Success = true
	result.Message = "System limits optimized"
	return result, nil
}

func (s *Service) configureNetworkManagerForRKE2Canal(hostConfig *HostOptimizeConfig) (*StepResult, error) {
	result := &StepResult{Name: "Configure NetworkManager"}
	conn, _ := s.sshManager.Connect(hostConfig.Host)

	_, stderr, err := conn.RunScript(optimizeNetworkManagerRKE2CanalScript)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to configure NetworkManager for RKE2 canal: %v (stderr: %s)", err, stderr)
		return result, err
	}

	result.Success = true
	result.Message = "NetworkManager configured to ignore RKE2 canal interfaces"
	return result, nil
}

func (s *Service) configureAppArmorForRKE2(hostConfig *HostOptimizeConfig) (*StepResult, error) {
	result := &StepResult{Name: "Configure AppArmor"}
	if !s.manageAppArmor || !ShouldManageAppArmorForHost(s.cluster, hostConfig.Host.Name) {
		result.Success = true
		result.Skipped = true
		result.Message = "Skipped (not applicable for this host role or stage)"
		return result, nil
	}

	conn, err := s.sshManager.Connect(hostConfig.Host)
	if err != nil {
		result.Message = fmt.Sprintf("SSH connection failed: %v", err)
		return result, fmt.Errorf("SSH connection failed for %s: %w", hostConfig.Host.Name, err)
	}

	targetK8sVersion := ""
	if s.cluster != nil {
		targetK8sVersion = s.cluster.Kubernetes.Version
	}
	msg, skipped, err := EnsureAppArmorForRKE2Node(conn, hostConfig.Host.Name, targetK8sVersion)
	if err != nil {
		result.Message = err.Error()
		return result, err
	}

	result.Success = true
	result.Skipped = skipped
	result.Message = msg
	return result, nil
}

// NewDefaultOptimizeConfig creates default optimization configuration
func NewDefaultOptimizeConfig() *OptimizeConfig {
	return &OptimizeConfig{
		Firewall: FirewallConfig{Disable: true},
		SELinux:  SELinuxConfig{Disable: true},
		Swap:     SwapConfig{Disable: true},
		Sysctl:   SysctlConfig{Optimize: true, Parameters: DefaultSysctlParams},
		Limits:   LimitsConfig{Optimize: true},
	}
}

// PrintResults prints optimization results
func PrintResults(results []*OptimizeResult) {
	logger.Log.Info("=== System Optimization Results ===")

	for _, result := range results {
		logger.Log.Infof("Host: %s (%s)", result.HostName, result.HostIP)
		if result.Success {
			logger.Log.Info("  Status: ✓ Success")
		} else {
			logger.Log.Info("  Status: ✗ Failed")
			if result.Error != "" {
				logger.Log.Infof("  Error: %s", result.Error)
			}
		}

		if len(result.Steps) > 0 {
			logger.Log.Info("  Steps:")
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

	logger.Log.Info("===================================")
}
