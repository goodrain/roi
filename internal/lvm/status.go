package lvm

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// StatusChecker LVM状态检查器
type StatusChecker struct {
	sshManager scope.SSHManager
}

// NewStatusChecker 创建状态检查器
func NewStatusChecker(sshManager scope.SSHManager) *StatusChecker {
	return &StatusChecker{
		sshManager: sshManager,
	}
}

// GetStatus 获取主机LVM状态
func (s *StatusChecker) GetStatus(hostConfig *HostLVMConfig) (*LVMStatus, error) {
	status := &LVMStatus{
		HostName: hostConfig.Host.Name,
		HostIP:   hostConfig.Host.Address,
		VGName:   hostConfig.Config.VGName,
		Status:   StatusUnknown,
	}

	conn, err := s.sshManager.Connect(hostConfig.Host)
	if err != nil {
		status.Status = StatusError
		status.DeviceInfo = fmt.Sprintf("SSH connection failed: %v", err)
		return status, err
	}

	// 检查物理卷
	s.checkPhysicalVolumes(conn, hostConfig.Config, status)

	// 检查卷组
	s.checkVolumeGroup(conn, hostConfig.Config, status)

	// 检查逻辑卷
	s.checkLogicalVolumes(conn, hostConfig.Config, status)

	// 检查挂载信息
	s.checkMountInfo(conn, hostConfig.Config, status)

	// 设置整体状态
	s.determineOverallStatus(status, hostConfig.Config)

	return status, nil
}

// checkPhysicalVolumes 检查物理卷
func (s *StatusChecker) checkPhysicalVolumes(conn scope.SSHConnection, config *LVMConfig, status *LVMStatus) {
	var foundDevices []string

	for _, device := range config.PVDevices {
		stdout, _, err := conn.RunCommand(fmt.Sprintf("pvs %s --noheadings 2>/dev/null", device))
		if err == nil && strings.TrimSpace(stdout) != "" {
			foundDevices = append(foundDevices, device)
		}
	}

	status.PVDevices = foundDevices
}

// checkVolumeGroup 检查卷组
func (s *StatusChecker) checkVolumeGroup(conn scope.SSHConnection, config *LVMConfig, status *LVMStatus) {
	stdout, _, err := conn.RunCommand(fmt.Sprintf("vgs %s --noheadings --units g --nosuffix 2>/dev/null", config.VGName))
	if err == nil && strings.TrimSpace(stdout) != "" {
		fields := strings.Fields(strings.TrimSpace(stdout))
		if len(fields) >= 6 {
			status.VGSize = fields[5] + "G"
			status.VGUsed = fields[4] + "G"
		}
	}
}

// checkLogicalVolumes 检查逻辑卷
func (s *StatusChecker) checkLogicalVolumes(conn scope.SSHConnection, config *LVMConfig, status *LVMStatus) {
	var lvDetails []LVInfo
	var lvNames []string

	for _, lv := range config.LVs {
		stdout, _, err := conn.RunCommand(fmt.Sprintf("lvs %s/%s --noheadings --units g --nosuffix 2>/dev/null", config.VGName, lv.Name))
		if err == nil && strings.TrimSpace(stdout) != "" {
			fields := strings.Fields(strings.TrimSpace(stdout))
			if len(fields) >= 3 {
				lvInfo := LVInfo{
					Name:       lv.Name,
					Size:       fields[3] + "G",
					MountPoint: lv.MountPoint,
					Status:     "Active",
				}
				lvDetails = append(lvDetails, lvInfo)
				lvNames = append(lvNames, lv.Name)
			}
		}
	}

	status.LVDetails = lvDetails
	status.LVs = lvNames
}

// checkMountInfo 检查挂载信息
func (s *StatusChecker) checkMountInfo(conn scope.SSHConnection, config *LVMConfig, status *LVMStatus) {
	var mountInfos []MountInfo

	for _, lv := range config.LVs {
		stdout, _, err := conn.RunCommand(fmt.Sprintf("df -h %s 2>/dev/null", lv.MountPoint))
		if err == nil && strings.TrimSpace(stdout) != "" {
			lines := strings.Split(strings.TrimSpace(stdout), "\n")
			if len(lines) > 1 {
				fields := strings.Fields(lines[1])
				if len(fields) >= 5 {
					mountInfo := MountInfo{
						Device:     fmt.Sprintf("/dev/%s/%s", config.VGName, lv.Name),
						MountPoint: lv.MountPoint,
						Size:       fields[1],
						Used:       fields[2],
						Available:  fields[3],
						Usage:      fields[4],
					}
					mountInfos = append(mountInfos, mountInfo)
				}
			}
		}
	}

	status.MountInfo = mountInfos
}

// determineOverallStatus 确定整体状态
func (s *StatusChecker) determineOverallStatus(status *LVMStatus, config *LVMConfig) {
	// 检查所有物理卷是否都已配置
	if len(status.PVDevices) == 0 {
		status.Status = StatusNotConfigured
		status.DeviceInfo = "No physical volumes configured"
		return
	}

	// 检查卷组
	if status.VGSize == "" {
		status.Status = StatusNotConfigured
		status.DeviceInfo = fmt.Sprintf("Volume group '%s' not found", config.VGName)
		return
	}

	// 检查逻辑卷
	if len(status.LVs) == 0 {
		status.Status = StatusNotConfigured
		status.DeviceInfo = "No logical volumes configured"
		return
	}

	// 检查挂载
	if len(status.MountInfo) != len(config.LVs) {
		status.Status = StatusNotConfigured
		status.DeviceInfo = fmt.Sprintf("Not all volumes are mounted (%d/%d)", len(status.MountInfo), len(config.LVs))
		return
	}

	// 全部正常
	status.Status = StatusConfigured
	status.DeviceInfo = fmt.Sprintf("%d PVs, VG: %s (%s), %d LVs mounted",
		len(status.PVDevices), config.VGName, status.VGSize, len(status.MountInfo))
}

// PrintStatus 打印LVM状态
func PrintStatus(statuses []*LVMStatus) {
	if len(statuses) == 0 {
		logger.Log.Info("No LVM configurations found")
		return
	}

	logger.Log.Info("=== LVM Status ===")
	logger.Log.Info("")

	for _, status := range statuses {
		logger.Log.Infof("Host: %s (%s)", status.HostName, status.HostIP)
		logger.Log.Infof("  Status: %s", status.Status)
		logger.Log.Infof("  Info: %s", status.DeviceInfo)

		if status.VGName != "" {
			logger.Log.Infof("  Volume Group: %s", status.VGName)
			if status.VGSize != "" {
				logger.Log.Infof("    Size: %s (Used: %s)", status.VGSize, status.VGUsed)
			}
		}

		if len(status.PVDevices) > 0 {
			logger.Log.Infof("  Physical Volumes: %s", strings.Join(status.PVDevices, ", "))
		}

		if len(status.LVDetails) > 0 {
			logger.Log.Info("  Logical Volumes:")
			for _, lv := range status.LVDetails {
				logger.Log.Infof("    - %s: %s -> %s (%s)",
					lv.Name, lv.Size, lv.MountPoint, lv.Status)
			}
		}

		if len(status.MountInfo) > 0 {
			logger.Log.Info("  Mount Points:")
			for _, mi := range status.MountInfo {
				logger.Log.Infof("    - %s: %s used of %s (%s)",
					mi.MountPoint, mi.Used, mi.Size, mi.Usage)
			}
		}

		logger.Log.Info("")
	}

	logger.Log.Info("==================")
}

// PrintValidationResults 打印验证结果
func PrintValidationResults(results []*ValidationResult) {
	if len(results) == 0 {
		logger.Log.Info("No validation results")
		return
	}

	logger.Log.Info("=== LVM Validation Results ===")
	logger.Log.Info("")

	allValid := true
	for _, result := range results {
		logger.Log.Infof("Host: %s (%s)", result.HostName, result.HostIP)

		if result.Valid {
			logger.Log.Info("  ✓ Valid")
		} else {
			logger.Log.Info("  ✗ Invalid")
			allValid = false
		}

		if len(result.Errors) > 0 {
			logger.Log.Info("  Errors:")
			for _, err := range result.Errors {
				logger.Log.Infof("    - %s", err)
			}
		}

		if len(result.Warnings) > 0 {
			logger.Log.Info("  Warnings:")
			for _, warn := range result.Warnings {
				logger.Log.Infof("    - %s", warn)
			}
		}

		logger.Log.Info("")
	}

	if allValid {
		logger.Log.Info("✓ All hosts passed validation")
	} else {
		logger.Log.Warn("✗ Some hosts failed validation")
	}

	logger.Log.Info("==============================")
}
