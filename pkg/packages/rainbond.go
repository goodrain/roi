package packages

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/constants"
)

// GetRainbondPackages 获取 Rainbond 相关包
func GetRainbondPackages(version string) []Package {
	if version == "" {
		version = constants.DefaultRainbondVersion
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
			Size:      50 * 1024, // 约 50KB
			Required:  true,
		},
	}

	return packages
}
