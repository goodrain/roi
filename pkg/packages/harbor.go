package packages

import "fmt"

const (
	DefaultDockerVersion        = "28.3.1"
	DefaultDockerComposeVersion = "v2.40.3"
	DefaultHarborVersion        = "v2.13.2"
)

// GetHarborPackages 获取 Harbor 相关包
func GetHarborPackages(version, arch string) []Package {
	if version == "" {
		version = DefaultHarborVersion
	}

	// 架构映射
	dockerArch := arch
	if arch == "arm64" {
		dockerArch = "aarch64"
	} else {
		dockerArch = "x86_64"
	}

	composeArch := arch
	if arch == "arm64" {
		composeArch = "aarch64"
	} else {
		composeArch = "x86_64"
	}

	packages := []Package{
		// Docker 二进制包
		{
			Name:      fmt.Sprintf("docker-%s.tgz", DefaultDockerVersion),
			Component: "harbor",
			Version:   DefaultDockerVersion,
			Arch:      arch,
			URLs: []string{
				fmt.Sprintf("https://mirrors.huaweicloud.com/docker-ce/linux/static/stable/%s/docker-%s.tgz", dockerArch, DefaultDockerVersion),
			},
			LocalPath: fmt.Sprintf("docker-%s.tgz", DefaultDockerVersion),
			Size:      60 * 1024 * 1024, // 约 60MB
			Required:  true,
		},

		// Docker Compose 二进制
		{
			Name:      fmt.Sprintf("docker-compose-%s-linux-%s", DefaultDockerComposeVersion, composeArch),
			Component: "harbor",
			Version:   DefaultDockerComposeVersion,
			Arch:      arch,
			URLs: []string{
				fmt.Sprintf("https://pkg.rainbond.com/dockercompose/releases/download/%s/docker-compose-linux-%s", DefaultDockerComposeVersion, composeArch),
			},
			LocalPath: fmt.Sprintf("docker-compose-%s-linux-%s", DefaultDockerComposeVersion, composeArch),
			Size:      45 * 1024 * 1024, // 约 45MB
			Required:  true,
		},

		// Harbor 离线安装包
		{
			Name:      fmt.Sprintf("harbor-offline-installer-%s.tgz", version),
			Component: "harbor",
			Version:   version,
			Arch:      "all", // Harbor 安装包不分架构
			URLs: []string{
				fmt.Sprintf("https://pkg.rainbond.com/harbor/releases/download/%s/harbor-offline-installer-%s.tgz", version, version),
			},
			LocalPath: fmt.Sprintf("harbor-offline-installer-%s.tgz", version),
			Size:      650 * 1024 * 1024, // 约 650MB
			Required:  true,
		},
	}

	return packages
}
