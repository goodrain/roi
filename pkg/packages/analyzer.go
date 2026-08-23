package packages

import (
	"fmt"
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
	if err := validateDownloadArch(a.arch); err != nil {
		return nil, err
	}

	manifest := NewManifest()

	// 1. RKE2 包（必需）
	rke2Pkgs := a.getRKE2Packages()
	manifest.AddPackages(rke2Pkgs)

	// 2. 存储包
	// NFS Client Provisioner Chart（需要下载）
	if a.cluster.Storage.NFS.Enabled && a.cluster.Storage.NFS.StorageClass.Enabled {
		nfsClientPkgs := GetNFSClientPackages("")
		manifest.AddPackages(nfsClientPkgs)
	}

	// 3. MySQL 包（如果启用）
	if a.cluster.Database.MySQL.Enabled {
		mysqlPkgs := GetMySQLPackages("")
		manifest.AddPackages(mysqlPkgs)
	}

	// 4. Rainbond 包（必需）
	rainbondPkgs := GetRainbondPackages(a.cluster.Rainbond.Version, a.arch)
	manifest.AddPackages(rainbondPkgs)

	// 5. SourceBuild 包（仅保留 CNB 离线资源，可选）
	if !a.excludeSourceBuild {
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
	if err := validateDownloadArch(a.arch); err != nil {
		return nil, err
	}

	manifest := NewManifest()

	componentMap := make(map[string]bool)
	for _, c := range components {
		componentMap[c] = true
	}

	// RKE2
	if componentMap["rke2"] {
		rke2Pkgs := a.getRKE2Packages()
		manifest.AddPackages(rke2Pkgs)
	}

	// Storage
	if componentMap["storage"] {
		// NFS Client Provisioner Chart（需要下载）
		if a.cluster.Storage.NFS.Enabled && a.cluster.Storage.NFS.StorageClass.Enabled {
			nfsClientPkgs := GetNFSClientPackages("")
			manifest.AddPackages(nfsClientPkgs)
		}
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

	// SourceBuild (仅保留 CNB 离线资源)
	if componentMap["sourcebuild"] {
		cnbPkgs := GetCNBPackages(a.arch)
		manifest.AddPackages(cnbPkgs)
		cnbImagePkgs := GetCNBImagePackages(a.arch)
		manifest.AddPackages(cnbImagePkgs)
	}

	return manifest, nil
}

func (a *Analyzer) getRKE2Packages() []Package {
	pkgs := GetRKE2Packages(a.cluster.Kubernetes.Version, a.arch)
	if !CNIRequiresCalicoImages(a.cluster.Kubernetes.CNI) {
		return pkgs
	}

	calicoPackageName := CalicoImagePackageName(a.arch)
	for i := range pkgs {
		if pkgs[i].Name == calicoPackageName {
			pkgs[i].Required = true
			break
		}
	}
	return pkgs
}

func validateDownloadArch(arch string) error {
	switch arch {
	case "amd64", "arm64", "all":
		return nil
	default:
		return fmt.Errorf("unsupported architecture %q (must be amd64, arm64, or all)", arch)
	}
}
