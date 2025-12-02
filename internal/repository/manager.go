package repository

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// Manager repository manager interface
type Manager interface {
	// Setup repository (online or offline)
	Setup() error

	// Restore original repository configuration
	Restore() error

	// InstallPackages installs system packages
	InstallPackages(packages []string) error

	// IsPackageInstalled checks if a package is installed
	IsPackageInstalled(pkg string) (bool, error)

	// IsOfflineMode returns true if offline mode is enabled
	IsOfflineMode() bool
}

// Config repository manager configuration
type Config struct {
	OfflineConfig v1alpha1.StorageOfflineConfig // Offline configuration
	Conn          scope.SSHConnection            // SSH connection
	Component     string                         // Component name (for logging)
}

// NewManager creates a new repository manager
// Automatically detects OS type and installation mode (online/offline)
func NewManager(cfg *Config) (Manager, error) {
	// 1. Detect OS
	osType, osVersion, err := DetectOS(cfg.Conn)
	if err != nil {
		return nil, fmt.Errorf("failed to detect OS: %w", err)
	}
	logger.Log.Infof("[%s] Detected OS: %s %s", cfg.Component, osType, osVersion)

	// 2. Determine mode (auto-detect based on isoPath)
	mode := "online"
	if cfg.OfflineConfig.IsOfflineMode() {
		mode = "offline"
	}
	logger.Log.Infof("[%s] Installation mode: %s", cfg.Component, mode)

	// 3. Create OS-specific repository manager
	switch osType {
	case "ubuntu", "debian":
		return NewAPTRepository(cfg, osType, osVersion, mode)
	case "centos", "rhel", "rocky", "almalinux", "anolis", "alinux", "alios":
		return NewYUMRepository(cfg, osType, osVersion, mode)
	case "suse", "opensuse", "opensuse-leap", "opensuse-tumbleweed", "sles":
		return NewZypperRepository(cfg, osType, osVersion, mode)
	default:
		return nil, fmt.Errorf("unsupported OS: %s", osType)
	}
}
