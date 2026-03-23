package packages

import (
	"fmt"
)

const (
	// MySQL Helm Chart配置
	MySQLChartName    = "mysql"
	MySQLChartVersion = "14.0.3"
)

// GetMySQLPackages 返回MySQL相关的包
func GetMySQLPackages(chartVersion string) []Package {
	if chartVersion == "" {
		chartVersion = MySQLChartVersion
	}

	chartFileName := fmt.Sprintf("%s-%s.tgz", MySQLChartName, chartVersion)

	packages := []Package{
		{
			Name:      chartFileName,
			Component: "mysql",
			Version:   chartVersion,
			Arch:      "all", // Helm chart不区分架构
			URLs: []string{
				// 使用Rainbond chart仓库镜像
				fmt.Sprintf("https://chart.rainbond.com/charts/%s", chartFileName),
			},
			SHA256:    "",            // Helm chart校验由Helm自己处理
			LocalPath: chartFileName, // 直接存储到offline-packages/mysql-14.0.3.tgz
			Size:      70 * 1024,     // ~70KB, chart.rainbond.com 不支持 HEAD 请求
			Required:  true,
		},
	}

	return packages
}
