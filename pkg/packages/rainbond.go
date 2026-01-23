package packages

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/constants"
)

// GetRainbondPackages 获取 Rainbond 相关包
func GetRainbondPackages(version, arch string) []Package {
	if version == "" {
		version = constants.DefaultRainbondVersion
	}

	// 架构映射
	rainbondArch := arch
	if arch == "arm64" {
		rainbondArch = "arm64"
	} else {
		rainbondArch = "amd64"
	}

	// 过滤掉 v 前缀和 -release 后缀用于文件名
	cleanVersion := strings.TrimPrefix(version, "v")
	cleanVersion = strings.TrimSuffix(cleanVersion, "-release")

	packages := []Package{
		// Rainbond Helm Chart (固定文件名，不带版本号)
		{
			Name:      "rainbond.tgz",
			Component: "rainbond",
			Version:   version,
			Arch:      "all",
			URLs: []string{
				// Rainbond Helm 仓库
				fmt.Sprintf("https://chart.rainbond.com/charts/rainbond-%s.tgz", cleanVersion),
			},
			LocalPath: "rainbond.tgz",
			Size:      0, // fetched from server
			Required:  true,
		},

		// Rainbond 镜像包
		{
			Name:      fmt.Sprintf("rainbond-images-%s.tar.zst", rainbondArch),
			Component: "rainbond",
			Version:   version,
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
