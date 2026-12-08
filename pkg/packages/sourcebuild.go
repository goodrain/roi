package packages

import "fmt"

// CNB image constants.
const (
	SourceBuildImageRegistry = "registry.cn-hangzhou.aliyuncs.com/goodrain"
	CNBBuildKitTag           = "v0.35.1-rainbond.1"
	CNBBuilderTag            = "0.0.98-security.1"
	CNBRunTag                = "0.0.73"
	CNBPHPBuilderTag         = "0.3.613"
	CNBPHPRunTag             = "0.1.141"
)

// ImageMapping defines the mapping from an imported image to its offline reference.
type ImageMapping struct {
	SourceImage    string
	TargetImage    string
	PushToRegistry bool
}

// GetCNBPackages returns the CNB buildpack packages for download.
func GetCNBPackages(arch string) []Package {
	if arch == "all" {
		packages := GetCNBPackages("amd64")
		return append(packages, GetCNBPackages("arm64")...)
	}

	downloadURL := fmt.Sprintf("https://pkg.rainbond.com/roi/cnb-packages-%s.tar.zst", arch)

	return []Package{
		{
			Name:      fmt.Sprintf("cnb-packages-%s.tar.zst", arch),
			Component: "sourcebuild",
			Version:   "latest",
			Arch:      arch,
			URLs:      []string{downloadURL},
			LocalPath: fmt.Sprintf("cnb-packages-%s.tar.zst", arch),
			Size:      0,
			Required:  false,
		},
	}
}

// GetCNBImagePackages returns the CNB image packages for download.
func GetCNBImagePackages(arch string) []Package {
	if arch == "all" {
		return []Package{
			{
				Name:      "cnb-images-multiarch.tar.zst",
				Component: "sourcebuild",
				Version:   "latest",
				Arch:      "all",
				URLs:      []string{"https://pkg.rainbond.com/roi/cnb-images-multiarch.tar.zst"},
				LocalPath: "cnb-images-multiarch.tar.zst",
				Size:      0,
				Required:  false,
			},
		}
	}

	downloadURL := fmt.Sprintf("https://pkg.rainbond.com/roi/cnb-images-%s.tar.zst", arch)

	return []Package{
		{
			Name:      fmt.Sprintf("cnb-images-%s.tar.zst", arch),
			Component: "sourcebuild",
			Version:   "latest",
			Arch:      arch,
			URLs:      []string{downloadURL},
			LocalPath: fmt.Sprintf("cnb-images-%s.tar.zst", arch),
			Size:      0,
			Required:  false,
		},
	}
}

// GetCNBImages returns the list of offline build images imported on chaos nodes.
func GetCNBImages(arch string) []string {
	images := []string{
		fmt.Sprintf("%s/buildkit:%s", SourceBuildImageRegistry, CNBBuildKitTag),
		fmt.Sprintf("%s/ubuntu-noble-builder:%s", SourceBuildImageRegistry, CNBBuilderTag),
		fmt.Sprintf("%s/ubuntu-noble-run:%s", SourceBuildImageRegistry, CNBRunTag),
	}
	if arch != "arm64" {
		images = append(images,
			fmt.Sprintf("%s/builder-jammy-full:%s", SourceBuildImageRegistry, CNBPHPBuilderTag),
			fmt.Sprintf("%s/run-jammy-full:%s", SourceBuildImageRegistry, CNBPHPRunTag),
		)
	}
	return images
}

// GetCNBImageMappings returns CNB image mappings. Builder images stay local on
// chaos nodes, while run images are published for lifecycle creator access.
func GetCNBImageMappings(arch string) []ImageMapping {
	mappings := []ImageMapping{
		{
			SourceImage: fmt.Sprintf("%s/ubuntu-noble-builder:%s", SourceBuildImageRegistry, CNBBuilderTag),
			TargetImage: fmt.Sprintf("goodrain.me/ubuntu-noble-builder:%s", CNBBuilderTag),
		},
		{
			SourceImage:    fmt.Sprintf("%s/ubuntu-noble-run:%s", SourceBuildImageRegistry, CNBRunTag),
			TargetImage:    fmt.Sprintf("goodrain.me/ubuntu-noble-run:%s", CNBRunTag),
			PushToRegistry: true,
		},
	}
	if arch != "arm64" {
		mappings = append(mappings,
			ImageMapping{
				SourceImage: fmt.Sprintf("%s/builder-jammy-full:%s", SourceBuildImageRegistry, CNBPHPBuilderTag),
				TargetImage: fmt.Sprintf("goodrain.me/builder-jammy-full:%s", CNBPHPBuilderTag),
			},
			ImageMapping{
				SourceImage:    fmt.Sprintf("%s/run-jammy-full:%s", SourceBuildImageRegistry, CNBPHPRunTag),
				TargetImage:    fmt.Sprintf("goodrain.me/run-jammy-full:%s", CNBPHPRunTag),
				PushToRegistry: true,
			},
		)
	}
	return mappings
}
