package lvm

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
)

// ConvertClusterToLVMConfigs 从集群配置转换为LVM配置
func ConvertClusterToLVMConfigs(cluster *v1alpha1.Cluster) []HostLVMConfig {
	var configs []HostLVMConfig

	// 检查LVM是否启用
	if !cluster.Storage.LVM.Enabled {
		return configs
	}

	// 遍历每个主机的LVM配置
	for i := range cluster.Hosts {
		host := &cluster.Hosts[i]

		// 查找该主机的LVM配置
		nodeLVMConfig, exists := cluster.Storage.LVM.Configs[host.Name]
		if !exists || len(nodeLVMConfig.Devices) == 0 {
			continue
		}

		lvmConfig := &LVMConfig{
			VGName:    nodeLVMConfig.VGName,
			PVDevices: nodeLVMConfig.Devices,
			LVs:       convertLogicalVolumes(nodeLVMConfig.LVs),
		}

		// 设置默认VG名称
		if lvmConfig.VGName == "" {
			lvmConfig.VGName = DefaultVGName
		}

		configs = append(configs, HostLVMConfig{
			Host:   host,
			Config: lvmConfig,
		})
	}

	return configs
}

// convertLogicalVolumes 转换逻辑卷配置
func convertLogicalVolumes(lvs []v1alpha1.LogicalVolume) []LogicalVolumeConfig {
	var configs []LogicalVolumeConfig

	for _, lv := range lvs {
		config := LogicalVolumeConfig{
			Name:       lv.Name,
			Size:       lv.Size,
			MountPoint: lv.MountPath,
			FileSystem: DefaultFileSystem, // v1alpha1没有文件系统字段,使用默认值
		}

		configs = append(configs, config)
	}

	return configs
}

// ValidateConfig 验证LVM配置
func ValidateConfig(config *LVMConfig) error {
	if config.VGName == "" {
		return fmt.Errorf("volume group name cannot be empty")
	}

	if len(config.PVDevices) == 0 {
		return fmt.Errorf("at least one physical volume device is required")
	}

	if len(config.LVs) == 0 {
		return fmt.Errorf("at least one logical volume is required")
	}

	// 验证每个逻辑卷
	for i, lv := range config.LVs {
		if lv.Name == "" {
			return fmt.Errorf("logical volume %d: name cannot be empty", i)
		}
		if lv.Size == "" {
			return fmt.Errorf("logical volume %s: size cannot be empty", lv.Name)
		}
		if lv.MountPoint == "" {
			return fmt.Errorf("logical volume %s: mount point cannot be empty", lv.Name)
		}
	}

	return nil
}

// GetMountPoint 获取逻辑卷的挂载点
func GetMountPoint(lvName string, configLV *LogicalVolumeConfig) string {
	if configLV != nil && configLV.MountPoint != "" {
		return configLV.MountPoint
	}

	// 根据逻辑卷名称返回默认挂载点
	switch lvName {
	case LVDocker:
		return MountDocker
	case LVContainerd:
		return MountContainerd
	case LVData:
		return MountData
	default:
		return fmt.Sprintf("/mnt/%s", lvName)
	}
}

// SetDefaults 设置默认值
func SetDefaults(config *LVMConfig) {
	if config.VGName == "" {
		config.VGName = DefaultVGName
	}

	for i := range config.LVs {
		if config.LVs[i].FileSystem == "" {
			config.LVs[i].FileSystem = DefaultFileSystem
		}
	}
}
