package packages

import "fmt"

const (
	DefaultNFSProvisionerVersion = "4.0.18"
	StoragePackagesBaseURL       = "https://pkg.rainbond.com/roi"
)

// GetNFSPackages 获取 NFS/LVM Server 相关包（包含 NFS 和 LVM 工具）
func GetNFSPackages() []Package {
	packages := []Package{
		// CentOS/RHEL NFS + LVM packages
		{
			Name:      "centos-nfs-lvm-packages.tar.gz",
			Component: "storage",
			Version:   "latest",
			Arch:      "all",
			URLs: []string{
				fmt.Sprintf("%s/centos-nfs-lvm-packages.tar.gz", StoragePackagesBaseURL),
			},
			LocalPath: "centos-nfs-lvm-packages.tar.gz",
			Size:      50 * 1024 * 1024, // 约 50MB
			Required:  true,
		},
		// Ubuntu NFS + LVM packages
		{
			Name:      "ubuntu-nfs-lvm-packages.tar.gz",
			Component: "storage",
			Version:   "latest",
			Arch:      "all",
			URLs: []string{
				fmt.Sprintf("%s/ubuntu-nfs-lvm-packages.tar.gz", StoragePackagesBaseURL),
			},
			LocalPath: "ubuntu-nfs-lvm-packages.tar.gz",
			Size:      50 * 1024 * 1024, // 约 50MB
			Required:  true,
		},
	}

	return packages
}

// GetLVMPackages 获取 LVM CSI 相关包
// LVM 工具已包含在 NFS 包中，不需要额外下载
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
