package packages

import (
	"fmt"
	"runtime"
	"strings"
)

const (
	DefaultNFSProvisionerVersion = "4.0.18"
	StoragePackagesBaseURL       = "https://pkg.rainbond.com/roi"
)

// DetectArch 检测当前系统架构
func DetectArch() string {
	arch := "amd64"
	if runtime.GOARCH == "arm64" {
		arch = "arm64"
	}
	return arch
}

// SupportedNFSLVMPackages 支持的 NFS/LVM 包列表（所有版本和架构）
var SupportedNFSLVMPackages = []string{
	"ubuntu-2204-amd64.tar.gz",
	"ubuntu-2204-arm64.tar.gz",
	"ubuntu-2404-amd64.tar.gz",
	"ubuntu-2404-arm64.tar.gz",
	"centos-stream-8-amd64.tar.gz",
	"centos-stream-8-arm64.tar.gz",
	"centos-stream-9-amd64.tar.gz",
	"centos-stream-9-arm64.tar.gz",
}

// GetNFSLVMPackageURL 根据操作系统、版本和架构获取 NFS/LVM 包的 URL
func GetNFSLVMPackageURL(osType, osVersion, arch string) (url, localPath string) {
	var fileName string
	if osType == "ubuntu" {
		versionStr := osVersion[0:2] + osVersion[3:5] // "22.04" -> "2204"
		fileName = fmt.Sprintf("ubuntu-%s-%s.tar.gz", versionStr, arch)
	} else {
		fileName = fmt.Sprintf("centos-%s-%s.tar.gz", osVersion, arch)
	}
	url = fmt.Sprintf("%s/nfs-lvm/%s", StoragePackagesBaseURL, fileName)
	localPath = fmt.Sprintf("nfs-lvm/%s", fileName)
	return
}

// IsOSVersionSupported 检查操作系统版本是否支持
func IsOSVersionSupported(osType, osVersion string) bool {
	// 直接根据包名检查
	var fileName string
	if osType == "ubuntu" {
		versionStr := osVersion[0:2] + osVersion[3:5]
		fileName = fmt.Sprintf("ubuntu-%s-", versionStr)
	} else if osType == "centos" {
		fileName = fmt.Sprintf("centos-%s-", osVersion)
	} else {
		return false
	}

	for _, pkg := range SupportedNFSLVMPackages {
		if strings.HasPrefix(pkg, fileName) {
			return true
		}
	}
	return false
}

// GetNFSPackages 获取 NFS/LVM 包列表（只下载当前架构的包）
func GetNFSPackages() []Package {
	packages := []Package{}
	currentArch := DetectArch()

	// 只下载当前架构的包
	for _, pkgName := range SupportedNFSLVMPackages {
		if strings.Contains(pkgName, currentArch) {
			packages = append(packages, Package{
				Name:      pkgName,
				Component: "storage",
				Version:   "latest",
				Arch:      currentArch,
				URLs: []string{
					fmt.Sprintf("%s/nfs-lvm/%s", StoragePackagesBaseURL, pkgName),
				},
				LocalPath: fmt.Sprintf("nfs-lvm/%s", pkgName),
				Size:      0, // fetched from server
				Required:  true,
			})
		}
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
			Size:      13 * 1024, // ~13KB, chart.rainbond.com 不支持 HEAD 请求
			Required:  true,
		},
	}

	return packages
}
