package lvm

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// Validator LVM验证器
type Validator struct {
	sshManager scope.SSHManager
}

// NewValidator 创建验证器
func NewValidator(sshManager scope.SSHManager) *Validator {
	return &Validator{
		sshManager: sshManager,
	}
}

// ValidateHost 验证主机LVM配置
func (v *Validator) ValidateHost(hostConfig *HostLVMConfig) *ValidationResult {
	result := &ValidationResult{
		HostName: hostConfig.Host.Name,
		HostIP:   hostConfig.Host.Address,
		Valid:    true,
	}

	// 1. 验证配置有效性
	if err := ValidateConfig(hostConfig.Config); err != nil {
		result.Valid = false
		result.Errors = append(result.Errors, fmt.Sprintf("Invalid configuration: %v", err))
		return result
	}

	// 2. 连接SSH
	conn, err := v.sshManager.Connect(hostConfig.Host)
	if err != nil {
		result.Valid = false
		result.Errors = append(result.Errors, fmt.Sprintf("SSH connection failed: %v", err))
		return result
	}

	// 3. 检查LVM工具
	if err := v.checkLVMTools(conn, result); err != nil {
		result.Valid = false
		return result
	}

	// 4. 检查设备
	if err := v.checkDevices(conn, hostConfig.Config, result); err != nil {
		result.Valid = false
		return result
	}

	// 5. 检查现有配置
	v.checkExistingConfig(conn, hostConfig.Config, result)

	return result
}

// checkLVMTools 检查LVM工具是否安装
func (v *Validator) checkLVMTools(conn scope.SSHConnection, result *ValidationResult) error {
	stdout, _, err := conn.RunCommand("which lvm")
	if err != nil {
		result.Errors = append(result.Errors,
			"LVM tools not found. Please install lvm2 package: yum install -y lvm2 || apt-get install -y lvm2")
		return err
	}

	if strings.TrimSpace(stdout) == "" {
		result.Errors = append(result.Errors, "LVM command not found in PATH")
		return fmt.Errorf("lvm not found")
	}

	return nil
}

// checkDevices 检查物理设备
func (v *Validator) checkDevices(conn scope.SSHConnection, config *LVMConfig, result *ValidationResult) error {
	for _, device := range config.PVDevices {
		// 检查设备是否存在
		stdout, _, err := conn.RunCommand(fmt.Sprintf("lsblk -n -o NAME %s 2>/dev/null", device))
		if err != nil || strings.TrimSpace(stdout) == "" {
			result.Errors = append(result.Errors,
				fmt.Sprintf("Device %s does not exist or is not accessible", device))
			continue
		}

		// 检查设备大小
		stdout, _, err = conn.RunCommand(fmt.Sprintf("lsblk -n -o SIZE -b %s", device))
		if err == nil {
			sizeBytes := strings.TrimSpace(stdout)
			if size, err := parseSize(sizeBytes); err == nil {
				sizeGB := size / (1024 * 1024 * 1024)
				if sizeGB < MinDeviceSize {
					result.Warnings = append(result.Warnings,
						fmt.Sprintf("Device %s size (%.2fGB) is less than recommended minimum (%dGB)",
							device, float64(sizeGB), MinDeviceSize))
				}
			}
		}

		// 检查设备是否已经被使用
		stdout, _, err = conn.RunCommand(fmt.Sprintf("pvs %s 2>/dev/null", device))
		if err == nil && strings.TrimSpace(stdout) != "" {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Device %s is already initialized as a physical volume", device))
		}

		// 检查设备是否有文件系统
		stdout, _, _ = conn.RunCommand(fmt.Sprintf("blkid %s", device))
		if strings.TrimSpace(stdout) != "" {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Device %s appears to have a filesystem. It will be wiped during LVM setup", device))
		}
	}

	if len(result.Errors) > 0 {
		return fmt.Errorf("device validation failed")
	}

	return nil
}

// checkExistingConfig 检查现有LVM配置
func (v *Validator) checkExistingConfig(conn scope.SSHConnection, config *LVMConfig, result *ValidationResult) {
	// 检查VG是否已存在
	stdout, _, err := conn.RunCommand(fmt.Sprintf("vgs %s 2>/dev/null", config.VGName))
	if err == nil && strings.TrimSpace(stdout) != "" {
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("Volume group '%s' already exists", config.VGName))
	}

	// 检查LV是否已存在
	for _, lv := range config.LVs {
		stdout, _, err := conn.RunCommand(fmt.Sprintf("lvs %s/%s 2>/dev/null", config.VGName, lv.Name))
		if err == nil && strings.TrimSpace(stdout) != "" {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Logical volume '%s/%s' already exists", config.VGName, lv.Name))
		}

		// 检查挂载点是否已被使用
		stdout, _, err = conn.RunCommand(fmt.Sprintf("mountpoint -q %s && echo 'mounted' || echo 'not mounted'", lv.MountPoint))
		if strings.TrimSpace(stdout) == "mounted" {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Mount point %s is already mounted", lv.MountPoint))
		}

		// 检查挂载点目录是否存在且不为空
		stdout, _, err = conn.RunCommand(fmt.Sprintf("[ -d %s ] && ls -A %s | head -1", lv.MountPoint, lv.MountPoint))
		if strings.TrimSpace(stdout) != "" {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Mount point %s exists and is not empty", lv.MountPoint))
		}
	}
}

// parseSize 解析大小字符串为字节数
func parseSize(sizeStr string) (int64, error) {
	sizeStr = strings.TrimSpace(sizeStr)

	// 如果已经是纯数字(字节),直接解析
	if size, err := fmt.Sscanf(sizeStr, "%d", new(int64)); err == nil && size == 1 {
		var bytes int64
		fmt.Sscanf(sizeStr, "%d", &bytes)
		return bytes, nil
	}

	// 处理带单位的大小
	var value float64
	var unit string

	if _, err := fmt.Sscanf(sizeStr, "%f%s", &value, &unit); err != nil {
		return 0, err
	}

	unit = strings.ToUpper(unit)
	multiplier := int64(1)

	switch unit {
	case "K", "KB", "KIB":
		multiplier = 1024
	case "M", "MB", "MIB":
		multiplier = 1024 * 1024
	case "G", "GB", "GIB":
		multiplier = 1024 * 1024 * 1024
	case "T", "TB", "TIB":
		multiplier = 1024 * 1024 * 1024 * 1024
	}

	return int64(value * float64(multiplier)), nil
}
