package packages

import "fmt"

const (
	DefaultNFSProvisionerVersion = "4.0.18"
)

// GetNFSPackages 获取 NFS Server 相关包
// NFS Server 使用 ISO 本地源安装，不需要下载包
func GetNFSPackages() []Package {
	return []Package{}
}

// GetLVMPackages 获取 LVM CSI 相关包
// LVM 使用 ISO 本地源安装，不需要下载包
func GetLVMPackages() []Package {
	return []Package{}
}

// GetNFSClientPackages 获取 NFS Client Provisioner Helm Chart
func GetNFSClientPackages(version string) []Package {
	if version == "" {
		version = DefaultNFSProvisionerVersion
	}

	packages := []Package{
		// NFS Subdir External Provisioner Helm Chart
		{
			Name:      fmt.Sprintf("nfs-subdir-external-provisioner-%s.tgz", version),
			Component: "storage",
			Version:   version,
			Arch:      "all",
			URLs: []string{
				// Helm Chart 仓库
				fmt.Sprintf("https://chart.rainbond.com/charts/nfs-subdir-external-provisioner-%s.tgz", version),
			},
			LocalPath: fmt.Sprintf("nfs-subdir-external-provisioner-%s.tgz", version),
			Size:      10 * 1024, // 约 10KB
			Required:  true,
		},
	}

	return packages
}
