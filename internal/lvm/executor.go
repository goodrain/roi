package lvm

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// Executor LVM命令执行器
type Executor struct {
	sshManager scope.SSHManager
}

// NewExecutor 创建执行器
func NewExecutor(sshManager scope.SSHManager) *Executor {
	return &Executor{
		sshManager: sshManager,
	}
}

// CreateLVM 创建LVM配置
func (e *Executor) CreateLVM(hostConfig *HostLVMConfig) error {
	logger.Log.Infof("Creating LVM configuration for host %s...", hostConfig.Host.Name)

	conn, err := e.sshManager.Connect(hostConfig.Host)
	if err != nil {
		return fmt.Errorf("failed to connect to host %s: %w", hostConfig.Host.Address, err)
	}

	config := hostConfig.Config

	// 1. 创建物理卷
	if err := e.createPhysicalVolumes(conn, config); err != nil {
		return fmt.Errorf("failed to create physical volumes: %w", err)
	}

	// 2. 创建卷组
	if err := e.createVolumeGroup(conn, config); err != nil {
		return fmt.Errorf("failed to create volume group: %w", err)
	}

	// 3. 创建逻辑卷
	if err := e.createLogicalVolumes(conn, config); err != nil {
		return fmt.Errorf("failed to create logical volumes: %w", err)
	}

	// 4. 格式化和挂载
	if err := e.formatAndMount(conn, config); err != nil {
		return fmt.Errorf("failed to format and mount: %w", err)
	}

	logger.Log.Infof("✓ LVM configuration created successfully on %s", hostConfig.Host.Name)
	return nil
}

// createPhysicalVolumes 创建物理卷
func (e *Executor) createPhysicalVolumes(conn scope.SSHConnection, config *LVMConfig) error {
	logger.Log.Info("Creating physical volumes...")

	for _, device := range config.PVDevices {
		// 检查设备是否已经是PV
		stdout, _, err := conn.RunCommand(fmt.Sprintf("pvs %s 2>/dev/null", device))
		if err == nil && strings.Contains(stdout, device) {
			logger.Log.Infof("Physical volume %s already exists, skipping", device)
			continue
		}

		// 擦除设备签名
		logger.Log.Infof("Wiping device %s...", device)
		_, stderr, err := conn.RunCommand(fmt.Sprintf("wipefs -a %s", device))
		if err != nil {
			return fmt.Errorf("failed to wipe device %s: %v (stderr: %s)", device, err, stderr)
		}

		// 创建物理卷
		logger.Log.Infof("Creating PV on %s...", device)
		stdout, stderr, err = conn.RunCommand(fmt.Sprintf("pvcreate %s", device))
		if err != nil {
			return fmt.Errorf("failed to create PV on %s: %v (stderr: %s)", device, err, stderr)
		}

		logger.Log.Infof("✓ Physical volume created: %s", device)
	}

	return nil
}

// createVolumeGroup 创建卷组
func (e *Executor) createVolumeGroup(conn scope.SSHConnection, config *LVMConfig) error {
	logger.Log.Infof("Creating volume group: %s", config.VGName)

	// 检查VG是否已存在
	stdout, _, err := conn.RunCommand(fmt.Sprintf("vgs %s 2>/dev/null", config.VGName))
	if err == nil && strings.Contains(stdout, config.VGName) {
		logger.Log.Infof("Volume group %s already exists, skipping", config.VGName)
		return nil
	}

	// 创建VG
	devices := strings.Join(config.PVDevices, " ")
	cmd := fmt.Sprintf("vgcreate %s %s", config.VGName, devices)

	stdout, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		return fmt.Errorf("failed to create VG %s: %v (stderr: %s)", config.VGName, err, stderr)
	}

	logger.Log.Infof("✓ Volume group created: %s", config.VGName)
	return nil
}

// createLogicalVolumes 创建逻辑卷
func (e *Executor) createLogicalVolumes(conn scope.SSHConnection, config *LVMConfig) error {
	logger.Log.Info("Creating logical volumes...")

	for _, lv := range config.LVs {
		// 检查LV是否已存在
		stdout, _, err := conn.RunCommand(fmt.Sprintf("lvs %s/%s 2>/dev/null", config.VGName, lv.Name))
		if err == nil && strings.Contains(stdout, lv.Name) {
			logger.Log.Infof("Logical volume %s/%s already exists, skipping", config.VGName, lv.Name)
			continue
		}

		// 创建LV
		cmd := fmt.Sprintf("lvcreate -L %s -n %s %s", lv.Size, lv.Name, config.VGName)

		logger.Log.Infof("Creating LV: %s/%s (%s)", config.VGName, lv.Name, lv.Size)
		stdout, stderr, err := conn.RunCommand(cmd)
		if err != nil {
			return fmt.Errorf("failed to create LV %s: %v (stderr: %s)", lv.Name, err, stderr)
		}

		logger.Log.Infof("✓ Logical volume created: %s/%s", config.VGName, lv.Name)
	}

	return nil
}

// formatAndMount 格式化并挂载逻辑卷
func (e *Executor) formatAndMount(conn scope.SSHConnection, config *LVMConfig) error {
	logger.Log.Info("Formatting and mounting logical volumes...")

	for _, lv := range config.LVs {
		devicePath := fmt.Sprintf("/dev/%s/%s", config.VGName, lv.Name)

		// 检查是否已格式化
		stdout, _, err := conn.RunCommand(fmt.Sprintf("blkid %s", devicePath))
		if err == nil && strings.Contains(stdout, lv.FileSystem) {
			logger.Log.Infof("Device %s already formatted with %s", devicePath, lv.FileSystem)
		} else {
			// 格式化
			logger.Log.Infof("Formatting %s with %s...", devicePath, lv.FileSystem)

			var mkfsCmd string
			switch lv.FileSystem {
			case "xfs":
				mkfsCmd = fmt.Sprintf("mkfs.xfs -f %s", devicePath)
			case "ext4":
				mkfsCmd = fmt.Sprintf("mkfs.ext4 -F %s", devicePath)
			default:
				return fmt.Errorf("unsupported filesystem: %s", lv.FileSystem)
			}

			_, stderr, err := conn.RunCommand(mkfsCmd)
			if err != nil {
				return fmt.Errorf("failed to format %s: %v (stderr: %s)", devicePath, err, stderr)
			}

			logger.Log.Infof("✓ Formatted: %s", devicePath)
		}

		// 创建挂载点
		logger.Log.Infof("Creating mount point: %s", lv.MountPoint)
		_, _, err = conn.RunCommand(fmt.Sprintf("mkdir -p %s", lv.MountPoint))
		if err != nil {
			return fmt.Errorf("failed to create mount point %s: %v", lv.MountPoint, err)
		}

		// 检查是否已挂载
		stdout, _, err = conn.RunCommand(fmt.Sprintf("mountpoint -q %s && echo 'mounted' || echo 'not mounted'", lv.MountPoint))
		if strings.TrimSpace(stdout) == "mounted" {
			logger.Log.Infof("Already mounted: %s", lv.MountPoint)
			continue
		}

		// 挂载
		logger.Log.Infof("Mounting %s to %s...", devicePath, lv.MountPoint)
		_, stderr, err := conn.RunCommand(fmt.Sprintf("mount %s %s", devicePath, lv.MountPoint))
		if err != nil {
			return fmt.Errorf("failed to mount %s: %v (stderr: %s)", devicePath, err, stderr)
		}

		// 添加到fstab
		fstabEntry := fmt.Sprintf("%s %s %s defaults 0 0", devicePath, lv.MountPoint, lv.FileSystem)

		// 检查fstab中是否已存在
		stdout, _, _ = conn.RunCommand(fmt.Sprintf("grep -q '%s' /etc/fstab && echo 'exists' || echo 'not exists'", devicePath))
		if strings.TrimSpace(stdout) != "exists" {
			logger.Log.Infof("Adding to /etc/fstab: %s", lv.MountPoint)
			_, stderr, err = conn.RunCommand(fmt.Sprintf("echo '%s' >> /etc/fstab", fstabEntry))
			if err != nil {
				logger.Log.Warnf("Failed to update /etc/fstab: %v (stderr: %s)", err, stderr)
			}
		}

		logger.Log.Infof("✓ Mounted: %s -> %s", devicePath, lv.MountPoint)
	}

	return nil
}

// RemoveLVM 移除LVM配置 (慎用!)
func (e *Executor) RemoveLVM(hostConfig *HostLVMConfig) error {
	logger.Log.Warnf("Removing LVM configuration from host %s...", hostConfig.Host.Name)

	conn, err := e.sshManager.Connect(hostConfig.Host)
	if err != nil {
		return fmt.Errorf("failed to connect to host %s: %w", hostConfig.Host.Address, err)
	}

	config := hostConfig.Config

	// 1. 卸载逻辑卷
	for _, lv := range config.LVs {
		devicePath := fmt.Sprintf("/dev/%s/%s", config.VGName, lv.Name)

		// 卸载
		logger.Log.Infof("Unmounting %s...", lv.MountPoint)
		conn.RunCommand(fmt.Sprintf("umount %s", lv.MountPoint))

		// 从fstab移除
		conn.RunCommand(fmt.Sprintf("sed -i '\\|%s|d' /etc/fstab", devicePath))
	}

	// 2. 删除逻辑卷
	for _, lv := range config.LVs {
		logger.Log.Infof("Removing LV %s/%s...", config.VGName, lv.Name)
		conn.RunCommand(fmt.Sprintf("lvremove -f %s/%s", config.VGName, lv.Name))
	}

	// 3. 删除卷组
	logger.Log.Infof("Removing VG %s...", config.VGName)
	conn.RunCommand(fmt.Sprintf("vgremove -f %s", config.VGName))

	// 4. 删除物理卷
	for _, device := range config.PVDevices {
		logger.Log.Infof("Removing PV %s...", device)
		conn.RunCommand(fmt.Sprintf("pvremove -f %s", device))
	}

	logger.Log.Infof("✓ LVM configuration removed from %s", hostConfig.Host.Name)
	return nil
}
