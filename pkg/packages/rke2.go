package packages

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/version"
)

// GetRKE2Packages 获取 RKE2 相关包
func GetRKE2Packages(rke2Version, arch string) []Package {
	if rke2Version == "" {
		rke2Version = version.DefaultRKE2Version
	}
	if arch == "all" {
		return getMultiArchRKE2Packages(rke2Version)
	}

	// 架构映射
	rke2Arch := arch
	if arch == "arm64" {
		rke2Arch = "arm64"
	} else {
		rke2Arch = "amd64"
	}

	packages := []Package{
		// RKE2 安装脚本
		{
			Name:      "install.sh",
			Component: "rke2",
			Version:   rke2Version,
			Arch:      "all",
			URLs: []string{
				"https://pkg.rainbond.com/rke2/rke2-install.sh",
			},
			LocalPath: "install.sh",
			Size:      0, // fetched from server
			Required:  true,
		},

		// RKE2 二进制包
		{
			Name:      fmt.Sprintf("rke2.linux-%s.tar.gz", rke2Arch),
			Component: "rke2",
			Version:   rke2Version,
			Arch:      arch,
			URLs: []string{
				fmt.Sprintf("https://pkg.rainbond.com/rke2/releases/download/%s/rke2.linux-%s.tar.gz", rke2Version, rke2Arch),
			},
			LocalPath: fmt.Sprintf("rke2.linux-%s.tar.gz", rke2Arch),
			Size:      0, // fetched from server
			Required:  true,
		},

		// RKE2 镜像包
		{
			Name:      fmt.Sprintf("rke2-images.linux-%s.tar.zst", rke2Arch),
			Component: "rke2",
			Version:   rke2Version,
			Arch:      arch,
			URLs: []string{
				fmt.Sprintf("https://pkg.rainbond.com/rke2/releases/download/%s/rke2-images.linux-%s.tar.zst", rke2Version, rke2Arch),
			},
			LocalPath: fmt.Sprintf("rke2-images.linux-%s.tar.zst", rke2Arch),
			Size:      0, // fetched from server
			Required:  true,
		},

		// Calico CNI 镜像包。roi download 始终下载，安装时仅 Calico CNI 必需。
		newCalicoImagePackage(rke2Version, arch),

		// SHA256 校验文件 (根据架构选择)
		{
			Name:      fmt.Sprintf("sha256sum-%s.txt", rke2Arch),
			Component: "rke2",
			Version:   rke2Version,
			Arch:      arch,
			URLs: []string{
				fmt.Sprintf("https://pkg.rainbond.com/rke2/releases/download/%s/sha256sum-%s.txt", rke2Version, rke2Arch),
			},
			LocalPath: fmt.Sprintf("sha256sum-%s.txt", rke2Arch),
			Size:      0, // fetched from server
			Required:  false,
		},
	}

	return packages
}

func getMultiArchRKE2Packages(rke2Version string) []Package {
	packages := []Package{
		{
			Name:      "install.sh",
			Component: "rke2",
			Version:   rke2Version,
			Arch:      "all",
			URLs: []string{
				"https://pkg.rainbond.com/rke2/rke2-install.sh",
			},
			LocalPath: "install.sh",
			Required:  true,
		},
	}

	for _, arch := range []string{"amd64", "arm64"} {
		packages = append(packages,
			Package{
				Name:      fmt.Sprintf("rke2.linux-%s.tar.gz", arch),
				Component: "rke2",
				Version:   rke2Version,
				Arch:      arch,
				URLs: []string{
					fmt.Sprintf("https://pkg.rainbond.com/rke2/releases/download/%s/rke2.linux-%s.tar.gz", rke2Version, arch),
				},
				LocalPath: fmt.Sprintf("rke2.linux-%s.tar.gz", arch),
				Required:  true,
			},
			Package{
				Name:      fmt.Sprintf("sha256sum-%s.txt", arch),
				Component: "rke2",
				Version:   rke2Version,
				Arch:      arch,
				URLs: []string{
					fmt.Sprintf("https://pkg.rainbond.com/rke2/releases/download/%s/sha256sum-%s.txt", rke2Version, arch),
				},
				LocalPath: fmt.Sprintf("sha256sum-%s.txt", arch),
				Required:  true,
			},
		)
	}

	packages = append(packages, Package{
		Name:      "rke2-images-multiarch.tar.zst",
		Component: "rke2",
		Version:   rke2Version,
		Arch:      "all",
		URLs: []string{
			fmt.Sprintf("https://pkg.rainbond.com/rke2/releases/download/%s/rke2-images-multiarch.tar.zst", rke2Version),
		},
		LocalPath: "rke2-images-multiarch.tar.zst",
		Required:  true,
	})

	packages = append(packages, newCalicoImagePackage(rke2Version, "all"))

	for _, arch := range []string{"amd64", "arm64"} {
		name := fmt.Sprintf("rke2-runtime-bootstrap-%s.tar.zst", arch)
		packages = append(packages, Package{
			Name:      name,
			Component: "rke2",
			Version:   rke2Version,
			Arch:      arch,
			URLs: []string{
				fmt.Sprintf("https://pkg.rainbond.com/rke2/releases/download/%s/%s", rke2Version, name),
			},
			LocalPath: name,
			Required:  true,
		})
	}

	return packages
}

// CalicoImagePackageName returns the Calico image archive name for a download architecture.
func CalicoImagePackageName(arch string) string {
	if arch == "all" {
		return "rke2-images-calico-multiarch.tar.zst"
	}
	return fmt.Sprintf("rke2-images-calico.linux-%s.tar.zst", arch)
}

// CNIRequiresCalicoImages reports whether the configured RKE2 CNI includes Calico.
func CNIRequiresCalicoImages(cni string) bool {
	for _, plugin := range strings.Split(strings.ToLower(cni), ",") {
		if strings.TrimSpace(plugin) == "calico" {
			return true
		}
	}
	return false
}

func newCalicoImagePackage(rke2Version, arch string) Package {
	name := CalicoImagePackageName(arch)

	return Package{
		Name:      name,
		Component: "rke2",
		Version:   rke2Version,
		Arch:      arch,
		URLs: []string{
			fmt.Sprintf("https://pkg.rainbond.com/rke2/releases/download/%s/%s", rke2Version, name),
		},
		LocalPath: name,
		Required:  false,
	}
}
