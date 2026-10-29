package version

import "strings"

// These variables are set at build time using -ldflags
// Example:
//
//	go build -ldflags "-X github.com/rainbond/rainbond-offline-installer/pkg/version.Version=v1.0.0 \
//	  -X github.com/rainbond/rainbond-offline-installer/pkg/version.RainbondVersion=vX.Y.Z-release \
//	  -X github.com/rainbond/rainbond-offline-installer/pkg/version.GitCommit=$(git rev-parse --short HEAD) \
//	  -X github.com/rainbond/rainbond-offline-installer/pkg/version.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
var (
	// Version is the ROI tool version
	Version = "dev"

	// RainbondVersion is the corresponding Rainbond version this ROI release supports.
	// This is the single source of truth for the default Rainbond version: the Makefile
	// and package-scripts read it from here. Change it with scripts/bump-rainbond-version.sh.
	RainbondVersion = "v6.10.1-release"

	// GitCommit is the git commit hash
	GitCommit = "unknown"

	// BuildTime is the build timestamp
	BuildTime = "unknown"
)

// Default versions for all components
const (
	// DefaultRKE2Version is the default Kubernetes (RKE2) version
	DefaultRKE2Version = "v1.30.4+rke2r1"
)

// GetShortVersion returns version info in short format
func GetShortVersion() string {
	return "roi " + Version + " (rainbond " + RainbondVersion + ")"
}

// NormalizeRainbondArtifactVersion converts a Rainbond release version like
// "vX.Y.Z-release" to the artifact version used by chart and package URLs.
func NormalizeRainbondArtifactVersion(ver string) string {
	ver = strings.TrimPrefix(ver, "v")
	ver = strings.TrimSuffix(ver, "-release")
	return ver
}
