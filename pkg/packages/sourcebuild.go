package packages

import "fmt"

// SourceBuild image constants
const (
	SourceBuildImageRegistry = "registry.cn-hangzhou.aliyuncs.com/goodrain"
	SourceBuildBuildkitTag   = "v0.12.0"
	SourceBuildBuilderTag    = "stable"
	SourceBuildRunnerTag     = "stable"
	SourceBuildProxyTag      = "offline-latest"
)

// GetSourceBuildImages returns the list of source build images
func GetSourceBuildImages(arch string) []string {
	return []string{
		fmt.Sprintf("%s/buildkit:%s", SourceBuildImageRegistry, SourceBuildBuildkitTag),
		fmt.Sprintf("%s/builder:%s-%s", SourceBuildImageRegistry, SourceBuildBuilderTag, arch),
		fmt.Sprintf("%s/runner:%s-%s", SourceBuildImageRegistry, SourceBuildRunnerTag, arch),
		fmt.Sprintf("%s/rbd-resource-proxy:%s", SourceBuildImageRegistry, SourceBuildProxyTag),
	}
}

// GetSourceBuildPackages returns the source build packages for download
func GetSourceBuildPackages(arch string) []Package {
	// Package download URL
	downloadURL := fmt.Sprintf("https://pkg.rainbond.com/roi/rainbond-images-sourcebuild-%s.tar.zst", arch)

	return []Package{
		{
			Name:      fmt.Sprintf("rainbond-images-sourcebuild-%s.tar.zst", arch),
			Component: "sourcebuild",
			Version:   "latest",
			Arch:      arch,
			URLs:      []string{downloadURL},
			LocalPath: fmt.Sprintf("rainbond-images-sourcebuild-%s.tar.zst", arch),
			Size:      1200 * 1024 * 1024, // ~1.2GB estimated
			Required:  false,              // Optional component
		},
	}
}

// SourceBuildImageMapping defines the mapping from source image to target image
type SourceBuildImageMapping struct {
	SourceImage string // Source image in tar archive
	TargetImage string // Target image to push to goodrain.me
}

// GetSourceBuildImageMappings returns the image mappings for tag and push
// Note: rbd-resource-proxy is not included here as it's used directly from the imported images
func GetSourceBuildImageMappings(arch string) []SourceBuildImageMapping {
	return []SourceBuildImageMapping{
		{
			SourceImage: fmt.Sprintf("%s/builder:%s-%s", SourceBuildImageRegistry, SourceBuildBuilderTag, arch),
			TargetImage: fmt.Sprintf("goodrain.me/builder:latest-%s", arch),
		},
		{
			SourceImage: fmt.Sprintf("%s/runner:%s-%s", SourceBuildImageRegistry, SourceBuildRunnerTag, arch),
			TargetImage: fmt.Sprintf("goodrain.me/runner:latest-%s", arch),
		},
	}
}

// GetResourceProxyImage returns the rbd-resource-proxy image name
func GetResourceProxyImage() string {
	return fmt.Sprintf("%s/rbd-resource-proxy:%s", SourceBuildImageRegistry, SourceBuildProxyTag)
}
