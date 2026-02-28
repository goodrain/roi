package packages

import (
	"runtime"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
)

// Analyzer 配置分析器
type Analyzer struct {
	cluster            *v1alpha1.Cluster
	arch               string // 系统架构
	excludeSourceBuild bool   // 是否排除源码构建包
}

// NewAnalyzer 创建配置分析器
func NewAnalyzer(cluster *v1alpha1.Cluster) *Analyzer {
	arch := "amd64"
	if runtime.GOARCH == "arm64" {
		arch = "arm64"
	}

	return &Analyzer{
		cluster:            cluster,
		arch:               arch,
		excludeSourceBuild: false, // 默认包含源码构建包
	}
}

// SetArch 设置架构（用于交叉下载）
func (a *Analyzer) SetArch(arch string) {
	a.arch = arch
}

// SetExcludeSourceBuild 设置是否排除源码构建包
func (a *Analyzer) SetExcludeSourceBuild(exclude bool) {
	a.excludeSourceBuild = exclude
}

// Analyze 分析配置并生成包清单
func (a *Analyzer) Analyze() (*PackageManifest, error) {
	manifest := NewManifest()

	// 1. RKE2 包（必需）
	rke2Pkgs := GetRKE2Packages(a.cluster.Kubernetes.Version, a.arch)
	manifest.AddPackages(rke2Pkgs)

	// TODO: Harbor installation - to be implemented later
	// 2. Harbor 包（如果启用）
	// if a.cluster.Registry.Harbor.Enabled {
	// 	harborPkgs := GetHarborPackages(a.cluster.Registry.Harbor.Version, a.arch)
	// 	manifest.AddPackages(harborPkgs)
	// }

	// 3. 存储包
	// TODO: NFS/LVM 包安装已禁用，用户需要手动安装
	// NFS Server packages (commented out - manual installation required)
	// if a.cluster.Storage.NFS.Enabled {
	// 	nfsPkgs := GetNFSPackages()
	// 	manifest.AddPackages(nfsPkgs)
	// }

	// NFS Client Provisioner Chart（需要下载）
	if a.cluster.Storage.NFS.Enabled && a.cluster.Storage.NFS.StorageClass.Enabled {
		nfsClientPkgs := GetNFSClientPackages("")
		manifest.AddPackages(nfsClientPkgs)
	}

	// LVM packages (commented out - manual installation required)
	// if a.cluster.Storage.LVM.Enabled {
	// 	lvmPkgs := GetLVMPackages()
	// 	manifest.AddPackages(lvmPkgs)
	// }

	// 4. MySQL 包（如果启用）
	if a.cluster.Database.MySQL.Enabled {
		mysqlPkgs := GetMySQLPackages("")
		manifest.AddPackages(mysqlPkgs)
	}

	// 5. Rainbond 包（必需）
	rainbondPkgs := GetRainbondPackages(a.cluster.Rainbond.Version, a.arch)
	manifest.AddPackages(rainbondPkgs)

	// 6. SourceBuild 包（离线源码构建，可选）
	if !a.excludeSourceBuild {
		sourcebuildPkgs := GetSourceBuildPackages(a.arch)
		manifest.AddPackages(sourcebuildPkgs)

		// CNB 包（离线 buildpack 依赖 + 镜像）
		cnbPkgs := GetCNBPackages(a.arch)
		manifest.AddPackages(cnbPkgs)
		cnbImagePkgs := GetCNBImagePackages(a.arch)
		manifest.AddPackages(cnbImagePkgs)
	}

	return manifest, nil
}

// AnalyzeComponents 只分析指定组件
func (a *Analyzer) AnalyzeComponents(components []string) (*PackageManifest, error) {
	manifest := NewManifest()

	componentMap := make(map[string]bool)
	for _, c := range components {
		componentMap[c] = true
	}

	// RKE2
	if componentMap["rke2"] {
		rke2Pkgs := GetRKE2Packages(a.cluster.Kubernetes.Version, a.arch)
		manifest.AddPackages(rke2Pkgs)
	}

	// TODO: Harbor installation - to be implemented later
	// Harbor
	// if componentMap["harbor"] && a.cluster.Registry.Harbor.Enabled {
	// 	harborPkgs := GetHarborPackages(a.cluster.Registry.Harbor.Version, a.arch)
	// 	manifest.AddPackages(harborPkgs)
	// }

	// Storage
	if componentMap["storage"] {
		// TODO: NFS/LVM 包安装已禁用，用户需要手动安装
		// NFS Server packages (commented out - manual installation required)
		// if a.cluster.Storage.NFS.Enabled {
		// 	nfsPkgs := GetNFSPackages()
		// 	manifest.AddPackages(nfsPkgs)
		// }

		// NFS Client Provisioner Chart（需要下载）
		if a.cluster.Storage.NFS.Enabled && a.cluster.Storage.NFS.StorageClass.Enabled {
			nfsClientPkgs := GetNFSClientPackages("")
			manifest.AddPackages(nfsClientPkgs)
		}

		// LVM packages (commented out - manual installation required)
		// if a.cluster.Storage.LVM.Enabled {
		// 	lvmPkgs := GetLVMPackages()
		// 	manifest.AddPackages(lvmPkgs)
		// }
	}

	// MySQL
	if componentMap["mysql"] && a.cluster.Database.MySQL.Enabled {
		mysqlPkgs := GetMySQLPackages("")
		manifest.AddPackages(mysqlPkgs)
	}

	// Rainbond
	if componentMap["rainbond"] {
		rainbondPkgs := GetRainbondPackages(a.cluster.Rainbond.Version, a.arch)
		manifest.AddPackages(rainbondPkgs)
	}

	// SourceBuild (离线源码构建)
	if componentMap["sourcebuild"] {
		sourcebuildPkgs := GetSourceBuildPackages(a.arch)
		manifest.AddPackages(sourcebuildPkgs)

		cnbPkgs := GetCNBPackages(a.arch)
		manifest.AddPackages(cnbPkgs)
		cnbImagePkgs := GetCNBImagePackages(a.arch)
		manifest.AddPackages(cnbImagePkgs)
	}

	return manifest, nil
}
