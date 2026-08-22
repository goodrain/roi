package install

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
)

// PackageMode represents the installation package mode
type PackageMode string

const (
	// PackageModeOnline means download all packages from internet
	PackageModeOnline PackageMode = "online"

	// PackageModeOffline means use local offline packages
	PackageModeOffline PackageMode = "offline"

	// PackageModeAuto means automatically detect based on offline packages availability
	PackageModeAuto PackageMode = "auto"
)

// getCoreRequiredOfflineFiles returns the minimum artifact set required for RKE2 preparation.
func getCoreRequiredOfflineFiles(multiArch bool) []string {
	if multiArch {
		return []string{
			"install.sh",
			"rke2.linux-amd64.tar.gz",
			"sha256sum-amd64.txt",
			"rke2.linux-arm64.tar.gz",
			"sha256sum-arm64.txt",
			"rke2-images-multiarch.tar.zst",
			"rke2-runtime-bootstrap-amd64.tar.zst",
			"rke2-runtime-bootstrap-arm64.tar.zst",
			"rainbond-images-multiarch.tar.zst",
		}
	}

	arch := detectLocalArch()
	return []string{
		"install.sh",
		fmt.Sprintf("rke2.linux-%s.tar.gz", arch),
		fmt.Sprintf("rke2-images.linux-%s.tar.zst", arch),
		fmt.Sprintf("rainbond-images-%s.tar.zst", arch),
	}
}

// getRequiredOfflineFiles returns the offline package files required for the current cluster.
func getRequiredOfflineFiles(cluster *v1alpha1.Cluster, multiArch bool) []string {
	if cluster == nil {
		return getCoreRequiredOfflineFiles(multiArch)
	}

	analyzer := packages.NewAnalyzer(cluster)
	if multiArch {
		analyzer.SetArch("all")
	} else {
		analyzer.SetArch(detectLocalArch())
	}
	analyzer.SetExcludeSourceBuild(true)

	manifest, err := analyzer.Analyze()
	if err != nil {
		logger.Log.Warnf("Failed to analyze required offline packages, falling back to core package set: %v", err)
		return getCoreRequiredOfflineFiles(multiArch)
	}

	requiredFiles := make([]string, 0, len(manifest.Packages))
	for _, pkg := range manifest.Packages {
		if !pkg.Required {
			continue
		}

		localPath := pkg.LocalPath
		if localPath == "" {
			localPath = pkg.Name
		}
		requiredFiles = append(requiredFiles, localPath)
	}

	if len(requiredFiles) == 0 {
		return getCoreRequiredOfflineFiles(multiArch)
	}

	return requiredFiles
}

// DetectPackageMode detects the installation package mode
// by checking whether the complete required package set is available.
func DetectPackageMode(cluster *v1alpha1.Cluster, multiArch ...bool) PackageMode {
	logger.Log.Info("Detecting installation mode...")

	offlinePkgDir := cluster.InstallMode.OfflinePkgDir
	if offlinePkgDir == "" {
		offlinePkgDir = "./offline-packages" // Default to offline-packages directory
	}

	missingFiles := getMissingOfflineFiles(cluster, offlinePkgDir, multiArchEnabled(multiArch))
	if len(missingFiles) == 0 {
		logger.Log.Info("✓ Complete offline package set detected → Using OFFLINE mode")
		return PackageModeOffline
	}

	logger.Log.Infof("Offline package set is incomplete (%d required file(s) missing) → Using ONLINE mode", len(missingFiles))
	return PackageModeOnline
}

func getMissingOfflineFiles(cluster *v1alpha1.Cluster, dir string, multiArch bool) []string {
	logger.Log.Debugf("Checking offline packages in: %s", dir)

	requiredOfflineFiles := getRequiredOfflineFiles(cluster, multiArch)
	missingFiles := make([]string, 0)

	for _, file := range requiredOfflineFiles {
		path := filepath.Join(dir, file)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			missingFiles = append(missingFiles, file)
			logger.Log.Debugf("  ✗ Missing: %s", file)
		} else {
			logger.Log.Debugf("  ✓ Found: %s", file)
		}
	}

	if len(missingFiles) > 0 {
		logger.Log.Debugf("Missing %d offline package files", len(missingFiles))
		return missingFiles
	}

	logger.Log.Debugf("All %d offline package files found", len(requiredOfflineFiles))
	return nil
}

// ValidatePackageMode validates the package mode configuration
func ValidatePackageMode(mode PackageMode, cluster *v1alpha1.Cluster, multiArch ...bool) error {
	switch mode {
	case PackageModeOnline:
		return validateOnlineMode(cluster)
	case PackageModeOffline:
		return validateOfflineMode(cluster, multiArchEnabled(multiArch))
	case PackageModeAuto:
		// Auto mode always valid, will detect at runtime
		return nil
	default:
		return fmt.Errorf("invalid package mode: %s (must be: online, offline, auto)", mode)
	}
}

// validateOnlineMode validates online mode requirements
func validateOnlineMode(cluster *v1alpha1.Cluster) error {
	logger.Log.Debug("Validating online mode requirements...")

	// Check if hosts have internet connectivity (will be checked at runtime)
	// Here we just validate configuration

	logger.Log.Debug("✓ Online mode validation passed")
	return nil
}

// validateOfflineMode validates offline mode requirements
func validateOfflineMode(cluster *v1alpha1.Cluster, multiArch bool) error {
	logger.Log.Debug("Validating offline mode requirements...")

	offlinePkgDir := cluster.InstallMode.OfflinePkgDir
	if offlinePkgDir == "" {
		offlinePkgDir = "./offline-packages"
	}

	missingFiles := getMissingOfflineFiles(cluster, offlinePkgDir, multiArch)
	if len(missingFiles) > 0 {
		message := fmt.Sprintf("offline package set is incomplete in %s; missing required files: %s", offlinePkgDir, strings.Join(missingFiles, ", "))
		if !multiArch && hasMultiArchImagePackages(offlinePkgDir) {
			message += fmt.Sprintf("; multiarch packages detected; use --multiarch or download packages for %s", detectLocalArch())
		}
		return fmt.Errorf("%s", message)
	}

	logger.Log.Debug("✓ Offline mode validation passed")
	return nil
}

func hasMultiArchImagePackages(dir string) bool {
	for _, name := range []string{"rke2-images-multiarch.tar.zst", "rainbond-images-multiarch.tar.zst"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			return false
		}
	}
	return true
}

func multiArchEnabled(values []bool) bool {
	return len(values) > 0 && values[0]
}

// GetPackageModeDescription returns a description of the package mode
func GetPackageModeDescription(mode PackageMode) string {
	switch mode {
	case PackageModeOnline:
		return "Online installation - download packages from internet"
	case PackageModeOffline:
		return "Offline installation - use local offline packages"
	case PackageModeAuto:
		return "Auto-detect installation mode based on offline packages availability"
	default:
		return "Unknown mode"
	}
}

// GetOfflinePackagePath returns the full path to an offline package file
func GetOfflinePackagePath(cluster *v1alpha1.Cluster, filename string) string {
	offlinePkgDir := cluster.InstallMode.OfflinePkgDir
	if offlinePkgDir == "" {
		offlinePkgDir = "./offline-packages"
	}
	return filepath.Join(offlinePkgDir, filename)
}

// GetMirrorURL returns the mirror URL for a component
func GetMirrorURL(cluster *v1alpha1.Cluster, component string) string {
	mirrors := cluster.InstallMode.Mirrors

	switch component {
	case "rke2":
		if mirrors.RKE2 != "" {
			return mirrors.RKE2
		}
		return "https://github.com/rancher/rke2" // Default
	case "helm":
		if mirrors.Helm != "" {
			return mirrors.Helm
		}
		return "https://get.helm.sh" // Default
	case "rainbond":
		if mirrors.Rainbond != "" {
			return mirrors.Rainbond
		}
		return "registry.cn-hangzhou.aliyuncs.com/goodrain" // Default
	default:
		return ""
	}
}

// IsOnlineMode checks if the current mode is online
func IsOnlineMode(mode PackageMode) bool {
	return mode == PackageModeOnline
}

// IsOfflineMode checks if the current mode is offline
func IsOfflineMode(mode PackageMode) bool {
	return mode == PackageModeOffline
}

// detectLocalArch detects the architecture of the local system
func detectLocalArch() string {
	// Try to run uname -m to get the architecture
	cmd := exec.Command("uname", "-m")
	output, err := cmd.Output()
	if err != nil {
		// Fallback to runtime.GOARCH if uname fails
		logger.Log.Debugf("Failed to detect local architecture using uname, falling back to runtime.GOARCH")
		return normalizeGoArch(runtime.GOARCH)
	}

	arch := strings.TrimSpace(string(output))
	normalized := normalizeArch(arch)
	if normalized == "" {
		logger.Log.Warnf("Unknown local architecture: %s, falling back to amd64", arch)
		return "amd64"
	}

	return normalized
}

// normalizeArch normalizes architecture names to standard format
// x86_64, amd64 -> amd64
// aarch64, arm64 -> arm64
func normalizeArch(arch string) string {
	switch arch {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	default:
		return ""
	}
}

// normalizeGoArch normalizes Go's GOARCH to our standard format
func normalizeGoArch(goarch string) string {
	switch goarch {
	case "amd64":
		return "amd64"
	case "arm64":
		return "arm64"
	default:
		logger.Log.Warnf("Unsupported GOARCH: %s, defaulting to amd64", goarch)
		return "amd64"
	}
}
