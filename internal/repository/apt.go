package repository

import (
	"fmt"
	"strings"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// APTRepository APT repository manager for Ubuntu/Debian
type APTRepository struct {
	conn      scope.SSHConnection
	mode      string // online or offline
	offline   v1alpha1.StorageOfflineConfig
	osType    string
	osVersion string
	component string
	timestamp string
}

// NewAPTRepository creates a new APT repository manager
func NewAPTRepository(cfg *Config, osType, osVersion, mode string) (*APTRepository, error) {
	return &APTRepository{
		conn:      cfg.Conn,
		mode:      mode,
		offline:   cfg.OfflineConfig,
		osType:    osType,
		osVersion: osVersion,
		component: cfg.Component,
		timestamp: time.Now().Format("20060102-150405"),
	}, nil
}

// IsOfflineMode returns true if offline mode is enabled
func (r *APTRepository) IsOfflineMode() bool {
	return r.mode == "offline"
}

// Setup sets up the repository (online or offline)
func (r *APTRepository) Setup() error {
	if r.mode == "online" {
		logger.Log.Infof("[%s] Using online mode, system default APT repositories", r.component)

		// Update package index in online mode
		logger.Log.Infof("[%s] Updating APT package index...", r.component)
		_, stderr, err := r.conn.RunCommand("apt-get update -qq")
		if err != nil {
			logger.Log.Warnf("[%s] apt-get update failed: %s (continuing anyway)", r.component, stderr)
			// Don't fail here - the system might already have updated cache
		} else {
			logger.Log.Infof("[%s] ✓ APT package index updated", r.component)
		}

		return nil
	}

	logger.Log.Infof("[%s] Using offline mode, setting up local APT repository from ISO...", r.component)

	// 1. Get ISO path
	isoPath, err := r.getISOPath()
	if err != nil {
		return err
	}

	// 2. Check if ISO exists
	logger.Log.Infof("[%s] Checking ISO file: %s", r.component, isoPath)
	_, _, err = r.conn.RunCommand(fmt.Sprintf("test -f %s", isoPath))
	if err != nil {
		return fmt.Errorf("ISO file not found: %s\nPlease upload the ISO file to the remote host before installation", isoPath)
	}
	logger.Log.Infof("[%s] ✓ ISO file exists", r.component)

	// 3. Backup original configuration
	logger.Log.Infof("[%s] Backing up original APT sources...", r.component)
	backupSuffix := fmt.Sprintf(".roi-backup-%s", r.timestamp)
	r.conn.RunCommand(fmt.Sprintf("cp /etc/apt/sources.list /etc/apt/sources.list%s 2>/dev/null || true", backupSuffix))
	r.conn.RunCommand(fmt.Sprintf("cp -r /etc/apt/sources.list.d /etc/apt/sources.list.d%s 2>/dev/null || true", backupSuffix))

	// 4. Determine mount directory
	mountDir := r.offline.MountDir
	if mountDir == "" {
		mountDir = "/tmp/roi-repository"
	}

	// 5. Create mount directory and mount ISO
	logger.Log.Infof("[%s] Mounting ISO to %s...", r.component, mountDir)
	script := fmt.Sprintf(`
mkdir -p %s
mount -t iso9660 -o loop %s %s 2>/dev/null || exit 1
`, mountDir, isoPath, mountDir)

	_, stderr, err := r.conn.RunScript(script)
	if err != nil {
		return fmt.Errorf("failed to mount ISO: %s", stderr)
	}
	logger.Log.Infof("[%s] ✓ ISO mounted successfully", r.component)

	// 6. Configure local APT source
	logger.Log.Infof("[%s] Configuring local APT repository...", r.component)
	sourceList := fmt.Sprintf("deb [trusted=yes] file://%s /", mountDir)
	script = fmt.Sprintf(`
mkdir -p /etc/apt/sources.list.d
rm -f /etc/apt/sources.list.d/*
echo '%s' > /etc/apt/sources.list.d/roi-offline.list
`, sourceList)

	_, stderr, err = r.conn.RunScript(script)
	if err != nil {
		return fmt.Errorf("failed to configure APT source: %s", stderr)
	}

	// 7. Update APT index
	logger.Log.Infof("[%s] Updating APT package index...", r.component)
	_, stderr, err = r.conn.RunCommand("apt-get update -qq")
	if err != nil {
		return fmt.Errorf("apt-get update failed: %s", stderr)
	}

	logger.Log.Infof("[%s] ✓ Offline APT repository setup completed", r.component)
	return nil
}

// Restore restores the original repository configuration
func (r *APTRepository) Restore() error {
	if r.mode == "online" {
		return nil
	}

	logger.Log.Infof("[%s] Restoring original APT configuration...", r.component)

	// 1. Restore configuration
	backupSuffix := fmt.Sprintf(".roi-backup-%s", r.timestamp)
	script := fmt.Sprintf(`
rm -rf /etc/apt/sources.list.d
cp /etc/apt/sources.list%s /etc/apt/sources.list 2>/dev/null || true
cp -r /etc/apt/sources.list.d%s /etc/apt/sources.list.d 2>/dev/null || true
`, backupSuffix, backupSuffix)
	r.conn.RunScript(script)

	// 2. Unmount ISO
	mountDir := r.offline.MountDir
	if mountDir == "" {
		mountDir = "/tmp/roi-repository"
	}
	r.conn.RunCommand(fmt.Sprintf("umount %s 2>/dev/null || true", mountDir))

	// 3. Update index
	r.conn.RunCommand("apt-get update -qq 2>/dev/null || true")

	logger.Log.Infof("[%s] ✓ APT configuration restored", r.component)
	return nil
}

// InstallPackages installs system packages
func (r *APTRepository) InstallPackages(packages []string) error {
	if len(packages) == 0 {
		return nil
	}

	// Check which packages need to be installed
	toInstall := []string{}
	for _, pkg := range packages {
		installed, _ := r.IsPackageInstalled(pkg)
		if !installed {
			toInstall = append(toInstall, pkg)
		}
	}

	if len(toInstall) == 0 {
		logger.Log.Infof("[%s] All required packages are already installed", r.component)
		return nil
	}

	logger.Log.Infof("[%s] Installing packages: %s", r.component, strings.Join(toInstall, ", "))
	cmd := fmt.Sprintf("DEBIAN_FRONTEND=noninteractive apt-get install -y %s", strings.Join(toInstall, " "))
	_, stderr, err := r.conn.RunCommand(cmd)
	if err != nil {
		return fmt.Errorf("package installation failed: %s", stderr)
	}

	logger.Log.Infof("[%s] ✓ Packages installed successfully", r.component)
	return nil
}

// IsPackageInstalled checks if a package is installed
func (r *APTRepository) IsPackageInstalled(pkg string) (bool, error) {
	_, _, err := r.conn.RunCommand(fmt.Sprintf("dpkg -s %s >/dev/null 2>&1", pkg))
	return err == nil, nil
}

// getISOPath gets the ISO path based on configuration and OS type
func (r *APTRepository) getISOPath() (string, error) {
	// Use isoPath if specified
	if r.offline.ISOPath != "" {
		return r.offline.ISOPath, nil
	}

	// Use isoPaths based on OS type
	if len(r.offline.ISOPaths) > 0 {
		if path, ok := r.offline.ISOPaths[r.osType]; ok {
			return path, nil
		}
	}

	return "", fmt.Errorf("no ISO path configured for OS: %s", r.osType)
}
