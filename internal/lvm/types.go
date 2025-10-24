package lvm

import "github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"

// LVMConfig LVM配置
type LVMConfig struct {
	VGName    string
	PVDevices []string
	LVs       []LogicalVolumeConfig
}

// LogicalVolumeConfig 逻辑卷配置
type LogicalVolumeConfig struct {
	Name       string
	Size       string
	MountPoint string
	FileSystem string
}

// LVMStatus LVM状态
type LVMStatus struct {
	HostName   string
	HostIP     string
	VGName     string
	PVDevices  []string
	LVs        []string
	Status     string
	DeviceInfo string
	VGSize     string
	VGUsed     string
	LVDetails  []LVInfo
	MountInfo  []MountInfo
}

// LVInfo 逻辑卷信息
type LVInfo struct {
	Name       string
	Size       string
	Used       string
	MountPoint string
	Status     string
}

// MountInfo 挂载信息
type MountInfo struct {
	Device     string
	MountPoint string
	Size       string
	Used       string
	Available  string
	Usage      string
}

// ValidationResult 验证结果
type ValidationResult struct {
	HostName string
	HostIP   string
	Valid    bool
	Errors   []string
	Warnings []string
}

// HostLVMConfig 主机LVM配置
type HostLVMConfig struct {
	Host   *v1alpha1.HostConfig
	Config *LVMConfig
}

// Constants
const (
	DefaultVGName      = "rainbond"
	DefaultFileSystem  = "xfs"
	MinDeviceSize      = 10 // GB

	// LV Names
	LVDocker      = "docker"
	LVContainerd  = "containerd"
	LVData        = "rainbond-data"

	// Mount Points
	MountDocker      = "/var/lib/docker"
	MountContainerd  = "/var/lib/containerd"
	MountData        = "/opt/rainbond"
)

// Status constants
const (
	StatusNotConfigured = "Not Configured"
	StatusConfigured    = "Configured"
	StatusError         = "Error"
	StatusUnknown       = "Unknown"
)
