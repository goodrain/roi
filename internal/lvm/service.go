package lvm

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// Service LVM服务编排
type Service struct {
	cluster    *v1alpha1.Cluster
	sshManager scope.SSHManager
	validator  *Validator
	executor   *Executor
	checker    *StatusChecker
	configs    []HostLVMConfig
}

// NewService 创建LVM服务
func NewService(cluster *v1alpha1.Cluster, sshManager scope.SSHManager) *Service {
	configs := ConvertClusterToLVMConfigs(cluster)

	return &Service{
		cluster:    cluster,
		sshManager: sshManager,
		validator:  NewValidator(sshManager),
		executor:   NewExecutor(sshManager),
		checker:    NewStatusChecker(sshManager),
		configs:    configs,
	}
}

// ShowStatus 显示LVM状态
func (s *Service) ShowStatus() error {
	logger.Log.Info("=== Checking LVM Status ===")

	if len(s.configs) == 0 {
		logger.Log.Info("No LVM configuration found in cluster")
		return nil
	}

	var statuses []*LVMStatus

	for i := range s.configs {
		status, err := s.checker.GetStatus(&s.configs[i])
		if err != nil {
			logger.Log.Warnf("Failed to get status for host %s: %v",
				s.configs[i].Host.Name, err)
			continue
		}
		statuses = append(statuses, status)
	}

	PrintStatus(statuses)
	return nil
}

// Validate 验证LVM配置
func (s *Service) Validate() error {
	logger.Log.Info("=== Validating LVM Configuration ===")

	if len(s.configs) == 0 {
		logger.Log.Info("No LVM configuration to validate")
		return nil
	}

	var results []*ValidationResult

	for i := range s.configs {
		logger.Log.Infof("Validating host %s...", s.configs[i].Host.Name)
		result := s.validator.ValidateHost(&s.configs[i])
		results = append(results, result)
	}

	PrintValidationResults(results)

	// 检查是否所有主机都通过验证
	for _, result := range results {
		if !result.Valid {
			return fmt.Errorf("validation failed for host %s", result.HostName)
		}
	}

	logger.Log.Info("✓ All LVM configurations validated successfully")
	return nil
}

// CreateLVM 创建LVM配置
func (s *Service) CreateLVM() error {
	logger.Log.Info("=== Creating LVM Configuration ===")

	if len(s.configs) == 0 {
		logger.Log.Info("No LVM configuration to create")
		return nil
	}

	// 1. 验证配置
	logger.Log.Info("Step 1: Validating configuration...")
	if err := s.Validate(); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}

	// 2. 创建LVM
	logger.Log.Info("Step 2: Creating LVM on hosts...")
	for i := range s.configs {
		if err := s.executor.CreateLVM(&s.configs[i]); err != nil {
			return fmt.Errorf("failed to create LVM on host %s: %w",
				s.configs[i].Host.Name, err)
		}
	}

	// 3. 验证创建结果
	logger.Log.Info("Step 3: Verifying LVM creation...")
	if err := s.VerifyCreation(); err != nil {
		return fmt.Errorf("LVM creation verification failed: %w", err)
	}

	logger.Log.Info("=== LVM Configuration Created Successfully ===")
	return nil
}

// VerifyCreation 验证LVM创建结果
func (s *Service) VerifyCreation() error {
	var statuses []*LVMStatus

	for i := range s.configs {
		status, err := s.checker.GetStatus(&s.configs[i])
		if err != nil {
			return fmt.Errorf("failed to get status for host %s: %w",
				s.configs[i].Host.Name, err)
		}

		if status.Status != StatusConfigured {
			return fmt.Errorf("host %s: LVM not properly configured (status: %s)",
				s.configs[i].Host.Name, status.Status)
		}

		statuses = append(statuses, status)
	}

	PrintStatus(statuses)
	logger.Log.Info("✓ All LVM configurations verified")
	return nil
}

// ShowAndCreate 显示状态并创建(如果需要)
func (s *Service) ShowAndCreate() error {
	logger.Log.Info("=== LVM Show and Create ===")

	if len(s.configs) == 0 {
		logger.Log.Info("No LVM configuration found in cluster")
		return nil
	}

	// 1. 检查当前状态
	logger.Log.Info("Checking current LVM status...")
	var needsCreation []HostLVMConfig

	for i := range s.configs {
		status, err := s.checker.GetStatus(&s.configs[i])
		if err != nil {
			logger.Log.Warnf("Failed to get status for host %s: %v",
				s.configs[i].Host.Name, err)
			needsCreation = append(needsCreation, s.configs[i])
			continue
		}

		logger.Log.Infof("Host %s: %s", s.configs[i].Host.Name, status.Status)

		if status.Status != StatusConfigured {
			needsCreation = append(needsCreation, s.configs[i])
		}
	}

	// 2. 如果都已配置,显示状态并返回
	if len(needsCreation) == 0 {
		logger.Log.Info("All LVM configurations are already in place")
		return s.ShowStatus()
	}

	// 3. 需要创建的主机
	logger.Log.Infof("LVM creation needed for %d host(s)", len(needsCreation))

	// 4. 验证配置
	logger.Log.Info("Validating LVM configuration...")
	var results []*ValidationResult
	for i := range needsCreation {
		result := s.validator.ValidateHost(&needsCreation[i])
		results = append(results, result)

		if !result.Valid {
			PrintValidationResults(results)
			return fmt.Errorf("validation failed for host %s", result.HostName)
		}
	}

	logger.Log.Info("✓ Validation passed")

	// 5. 创建LVM
	logger.Log.Info("Creating LVM configuration...")
	for i := range needsCreation {
		if err := s.executor.CreateLVM(&needsCreation[i]); err != nil {
			return fmt.Errorf("failed to create LVM on host %s: %w",
				needsCreation[i].Host.Name, err)
		}
	}

	// 6. 显示最终状态
	logger.Log.Info("LVM creation completed. Final status:")
	return s.ShowStatus()
}

// RemoveLVM 移除LVM配置(慎用!)
func (s *Service) RemoveLVM() error {
	logger.Log.Warn("=== Removing LVM Configuration ===")
	logger.Log.Warn("WARNING: This will destroy all data on LVM volumes!")

	if len(s.configs) == 0 {
		logger.Log.Info("No LVM configuration to remove")
		return nil
	}

	for i := range s.configs {
		if err := s.executor.RemoveLVM(&s.configs[i]); err != nil {
			logger.Log.Errorf("Failed to remove LVM on host %s: %v",
				s.configs[i].Host.Name, err)
			continue
		}
	}

	logger.Log.Info("LVM configuration removal completed")
	return nil
}

// GetConfigs 获取LVM配置列表
func (s *Service) GetConfigs() []HostLVMConfig {
	return s.configs
}

// HasLVMConfig 检查是否有LVM配置
func (s *Service) HasLVMConfig() bool {
	return len(s.configs) > 0
}
