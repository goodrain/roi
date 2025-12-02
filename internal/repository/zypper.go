package repository

import (
	"fmt"
	"strings"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// ZypperRepository Zypper repository manager for SUSE/openSUSE
type ZypperRepository struct {
	conn      scope.SSHConnection
	mode      string // online or offline
	offline   v1alpha1.StorageOfflineConfig
	osType    string
	osVersion string
	component string
	timestamp string
}

// NewZypperRepository creates a new Zypper repository manager
func NewZypperRepository(cfg *Config, osType, osVersion, mode string) (*ZypperRepository, error) {
	return &ZypperRepository{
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
func (r *ZypperRepository) IsOfflineMode() bool {
	return r.mode == "offline"
}

// Setup sets up the repository (online or offline)
func (r *ZypperRepository) Setup() error {
	if r.mode == "online" {
		logger.Log.Infof("[%s] Using online mode, system default Zypper repositories", r.component)

		// Update package cache in online mode
		logger.Log.Infof("[%s] Updating Zypper package cache...", r.component)
		_, stderr, err := r.conn.RunCommand("zypper refresh -q")
		if err != nil {
			logger.Log.Warnf("[%s] zypper refresh failed: %s (continuing anyway)", r.component, stderr)
			// Don't fail here - the system might already have updated cache
		} else {
			logger.Log.Infof("[%s] ✓ Package cache updated", r.component)
		}

		return nil
	}

	logger.Log.Infof("[%s] Using offline mode, setting up local Zypper repository from ISO...", r.component)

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
	logger.Log.Infof("[%s] Backing up original Zypper repositories...", r.component)
	backupSuffix := fmt.Sprintf(".roi-backup-%s", r.timestamp)
	r.conn.RunCommand(fmt.Sprintf("cp -r /etc/zypp/repos.d /etc/zypp/repos.d%s 2>/dev/null || true", backupSuffix))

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

	// 6. Configure local Zypper repository
	logger.Log.Infof("[%s] Configuring local Zypper repository...", r.component)

	// Disable all existing repositories
	r.conn.RunCommand("zypper modifyrepo --disable --all")

	// Add local repository
	cmd := fmt.Sprintf("zypper addrepo --no-gpgcheck --refresh file://%s roi-offline", mountDir)
	_, stderr, err = r.conn.RunCommand(cmd)
	if err != nil {
		return fmt.Errorf("failed to add Zypper repository: %s", stderr)
	}

	// 7. Update Zypper cache
	logger.Log.Infof("[%s] Updating Zypper cache...", r.component)
	_, stderr, err = r.conn.RunCommand("zypper refresh roi-offline")
	if err != nil {
		return fmt.Errorf("zypper refresh failed: %s", stderr)
	}

	logger.Log.Infof("[%s] ✓ Offline Zypper repository setup completed", r.component)
	return nil
}

// Restore restores the original repository configuration
func (r *ZypperRepository) Restore() error {
	if r.mode == "online" {
		return nil
	}

	logger.Log.Infof("[%s] Restoring original Zypper configuration...", r.component)

	// 1. Remove offline repository
	r.conn.RunCommand("zypper removerepo roi-offline 2>/dev/null || true")

	// 2. Restore configuration
	backupSuffix := fmt.Sprintf(".roi-backup-%s", r.timestamp)
	script := fmt.Sprintf(`
rm -rf /etc/zypp/repos.d
cp -r /etc/zypp/repos.d%s /etc/zypp/repos.d 2>/dev/null || true
`, backupSuffix)
	r.conn.RunScript(script)

	// 3. Unmount ISO
	mountDir := r.offline.MountDir
	if mountDir == "" {
		mountDir = "/tmp/roi-repository"
	}
	r.conn.RunCommand(fmt.Sprintf("umount %s 2>/dev/null || true", mountDir))

	// 4. Update cache
	r.conn.RunCommand("zypper refresh 2>/dev/null || true")

	logger.Log.Infof("[%s] ✓ Zypper configuration restored", r.component)
	return nil
}

// InstallPackages installs system packages
func (r *ZypperRepository) InstallPackages(packages []string) error {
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
	cmd := fmt.Sprintf("zypper install -y %s", strings.Join(toInstall, " "))
	_, stderr, err := r.conn.RunCommand(cmd)
	if err != nil {
		return fmt.Errorf("package installation failed: %s", stderr)
	}

	logger.Log.Infof("[%s] ✓ Packages installed successfully", r.component)
	return nil
}

// IsPackageInstalled checks if a package is installed
func (r *ZypperRepository) IsPackageInstalled(pkg string) (bool, error) {
	_, _, err := r.conn.RunCommand(fmt.Sprintf("rpm -q %s >/dev/null 2>&1", pkg))
	return err == nil, nil
}

// getISOPath gets the ISO path based on configuration and OS type
func (r *ZypperRepository) getISOPath() (string, error) {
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
