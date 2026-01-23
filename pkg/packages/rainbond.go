package packages

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/version"
)

// GetRainbondPackages 获取 Rainbond 相关包
func GetRainbondPackages(ver, arch string) []Package {
	if ver == "" {
		ver = version.RainbondVersion
	}

	// 架构映射
	rainbondArch := arch
	if arch == "arm64" {
		rainbondArch = "arm64"
	} else {
		rainbondArch = "amd64"
	}

	// 过滤掉 v 前缀和 -release 后缀用于文件名
	cleanVersion := strings.TrimPrefix(ver, "v")
	cleanVersion = strings.TrimSuffix(cleanVersion, "-release")

	packages := []Package{
		// Rainbond Helm Chart (固定文件名，不带版本号)
		{
			Name:      "rainbond.tgz",
			Component: "rainbond",
			Version:   ver,
			Arch:      "all",
			URLs: []string{
				// Rainbond Helm 仓库
				fmt.Sprintf("https://chart.rainbond.com/charts/rainbond-%s.tgz", cleanVersion),
			},
			LocalPath: "rainbond.tgz",
			Size:      41 * 1024, // ~41KB, chart.rainbond.com 不支持 HEAD 请求
			Required:  true,
		},

		// Rainbond 镜像包
		{
			Name:      fmt.Sprintf("rainbond-images-%s.tar.zst", rainbondArch),
			Component: "rainbond",
			Version:   ver,
			Arch:      arch,
			URLs: []string{
				fmt.Sprintf("https://pkg.rainbond.com/roi/rainbond-images-%s-%s.tar.zst", cleanVersion, rainbondArch),
			},
			LocalPath: fmt.Sprintf("rainbond-images-%s.tar.zst", rainbondArch),
			Size:      0, // fetched from server
			Required:  true,
		},
	}

	return packages
}
