package lvm

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// AutoExecutor executes automatic LVM configuration
type AutoExecutor struct {
	conn    scope.SSHConnection
	config  *v1alpha1.LVMConfig
	cluster *v1alpha1.Cluster
}

// NewAutoExecutor creates a new auto executor
func NewAutoExecutor(conn scope.SSHConnection, cluster *v1alpha1.Cluster) *AutoExecutor {
	return &AutoExecutor{
		conn:    conn,
		config:  &cluster.Storage.LVM,
		cluster: cluster,
	}
}

// AutoExecute executes the complete auto-configuration process
func (e *AutoExecutor) AutoExecute() error {
	logger.Log.Info("=== Starting LVM Auto-Configuration ===")

	// Step 1: Check prerequisites
	if err := e.checkPrerequisites(); err != nil {
		return fmt.Errorf("prerequisite check failed: %w", err)
	}

	// Step 2: Scan disks
	scanner := NewScanner(e.conn)
	allDisks, err := scanner.ScanAvailableDisks()
	if err != nil {
		return fmt.Errorf("disk scanning failed: %w", err)
	}

	PrintDiskInfo(allDisks)

	// Filter available disks
	var availableDisks []*DiskInfo
	if len(e.config.Devices) > 0 {
		// Use specified devices
		availableDisks, err = e.filterSpecifiedDevices(allDisks)
		if err != nil {
			return err
		}
	} else {
		// Use all available disks
		availableDisks = FilterAvailableDisks(allDisks)
		if len(availableDisks) == 0 {
			return fmt.Errorf("no available disks found for LVM configuration")
		}
	}

	// Step 3: Create plan
	planner := NewPlanner(e.config)
	plan, err := planner.AutoPlan(availableDisks)
	if err != nil {
		return fmt.Errorf("planning failed: %w", err)
	}

	// Validate plan
	if err := planner.ValidatePlan(plan); err != nil {
		return fmt.Errorf("plan validation failed: %w", err)
	}

	PrintPlan(plan)

	// Step 4: User confirmation
	confirmed, err := PromptConfirmation(plan)
	if err != nil {
		return err
	}
	if !confirmed {
		logger.Log.Info("LVM configuration cancelled by user")
		return nil
	}

	// Step 5: Execute plan
	if err := e.executePlan(plan); err != nil {
		return fmt.Errorf("execution failed: %w", err)
	}

	// Step 6: Verify
	if err := e.verify(plan); err != nil {
		return fmt.Errorf("verification failed: %w", err)
	}

	logger.Log.Info("=== LVM Auto-Configuration Completed Successfully ===")
	return nil
}

// checkPrerequisites checks if LVM tools are installed
func (e *AutoExecutor) checkPrerequisites() error {
	logger.Log.Info("Checking LVM prerequisites...")

	// Detect OS type
	osID, _, _ := e.conn.RunCommand("cat /etc/os-release | grep '^ID=' | cut -d'=' -f2 | tr -d '\"'")
	osID = strings.TrimSpace(osID)

	var isRHEL bool
	var packageFile string
	var packageDir string

	// Determine OS type and package info (same package as NFS - includes LVM tools)
	if osID == "centos" || osID == "rhel" || osID == "rocky" || osID == "almalinux" || osID == "anolis" || osID == "alinux" || osID == "alios" || osID == "fedora" {
		isRHEL = true
		packageFile = "centos-nfs-lvm-packages.tar.gz"
		packageDir = "centos-nfs-lvm-packages"
		logger.Log.Debug("Detected RHEL-based system")
	} else {
		isRHEL = false
		packageFile = "ubuntu-nfs-lvm-packages.tar.gz"
		packageDir = "ubuntu-nfs-lvm-packages"
		logger.Log.Debug("Detected Ubuntu system")
	}

	// Install LVM packages (lvm2, xfsprogs are in the same package as NFS)
	logger.Log.Info("Installing LVM tools...")
	if err := installStoragePackages(e.conn, isRHEL, packageFile, packageDir); err != nil {
		return fmt.Errorf("failed to install LVM packages: %w", err)
	}

	logger.Log.Info("✓ LVM prerequisites checked")
	return nil
}

// filterSpecifiedDevices filters disks based on user-specified devices
func (e *AutoExecutor) filterSpecifiedDevices(allDisks []*DiskInfo) ([]*DiskInfo, error) {
	var filtered []*DiskInfo
	for _, devicePath := range e.config.Devices {
		found := false
		for _, disk := range allDisks {
			if disk.Path == devicePath {
				if !disk.IsAvailable {
					return nil, fmt.Errorf("specified device %s is not available: %s",
						devicePath, disk.Reason)
				}
				filtered = append(filtered, disk)
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("specified device %s not found", devicePath)
		}
	}
	return filtered, nil
}

// executePlan executes the LVM configuration plan
func (e *AutoExecutor) executePlan(plan *LVMPlan) error {
	logger.Log.Info("\nExecuting LVM configuration...")

	// Step 1: Create physical volumes
	logger.Log.Info("Step 1/5: Creating physical volumes...")
	for _, device := range plan.Devices {
		logger.Log.Infof("Creating PV on %s...", device)
		_, stderr, err := e.conn.RunCommand(fmt.Sprintf("pvcreate -y %s", device))
		if err != nil {
			return fmt.Errorf("failed to create PV on %s (stderr: %s): %w", device, stderr, err)
		}
		logger.Log.Infof("✓ Created PV: %s", device)
	}

	// Step 2: Create volume group
	logger.Log.Info("Step 2/5: Creating volume group...")
	vgcreateCmd := fmt.Sprintf("vgcreate %s %s", plan.VGName, strings.Join(plan.Devices, " "))
	_, stderr, err := e.conn.RunCommand(vgcreateCmd)
	if err != nil {
		return fmt.Errorf("failed to create VG (stderr: %s): %w", stderr, err)
	}
	logger.Log.Infof("✓ Created VG: %s", plan.VGName)

	// Step 3: Create logical volumes
	logger.Log.Info("Step 3/5: Creating logical volumes...")
	for _, lv := range plan.LVs {
		logger.Log.Infof("Creating LV: %s (%s)...", lv.Name, lv.SizeStr)
		lvcreateCmd := fmt.Sprintf("lvcreate -L %dB -n %s %s",
			lv.Size, lv.Name, plan.VGName)
		_, stderr, err := e.conn.RunCommand(lvcreateCmd)
		if err != nil {
			return fmt.Errorf("failed to create LV %s (stderr: %s): %w", lv.Name, stderr, err)
		}
		logger.Log.Infof("✓ Created LV: %s (%s)", lv.Name, lv.SizeStr)
	}

	// Step 4: Format and mount
	logger.Log.Info("Step 4/5: Formatting and mounting filesystems...")
	for _, lv := range plan.LVs {
		lvPath := fmt.Sprintf("/dev/%s/%s", plan.VGName, lv.Name)

		// Format
		logger.Log.Infof("Formatting %s as %s...", lvPath, lv.FSType)
		mkfsCmd := fmt.Sprintf("mkfs.%s -f %s", lv.FSType, lvPath)
		_, stderr, err := e.conn.RunCommand(mkfsCmd)
		if err != nil {
			return fmt.Errorf("failed to format %s (stderr: %s): %w", lvPath, stderr, err)
		}

		// Get UUID
		stdout, _, err := e.conn.RunCommand(fmt.Sprintf("blkid -s UUID -o value %s", lvPath))
		if err != nil {
			return fmt.Errorf("failed to get UUID for %s: %w", lvPath, err)
		}
		uuid := strings.TrimSpace(stdout)

		// Create mount point
		logger.Log.Infof("Creating mount point %s...", lv.MountPath)
		_, stderr, err = e.conn.RunCommand(fmt.Sprintf("mkdir -p %s", lv.MountPath))
		if err != nil {
			return fmt.Errorf("failed to create mount point %s (stderr: %s): %w", lv.MountPath, stderr, err)
		}

		// Check if already mounted (cleanup if needed)
		checkMountCmd := fmt.Sprintf("mountpoint -q %s", lv.MountPath)
		_, _, err = e.conn.RunCommand(checkMountCmd)
		if err == nil {
			// Already mounted, unmount first
			logger.Log.Warnf("Mount point %s already mounted, unmounting first...", lv.MountPath)
			_, _, _ = e.conn.RunCommand(fmt.Sprintf("umount %s", lv.MountPath))
		}

		// Mount
		logger.Log.Infof("Mounting %s to %s...", lvPath, lv.MountPath)
		mountCmd := fmt.Sprintf("mount %s %s", lvPath, lv.MountPath)
		_, stderr, err = e.conn.RunCommand(mountCmd)
		if err != nil {
			// Get more diagnostic info
			lsOutput, _, _ := e.conn.RunCommand(fmt.Sprintf("ls -la %s", lv.MountPath))
			return fmt.Errorf("failed to mount %s to %s\n  stderr: %s\n  ls output: %s",
				lvPath, lv.MountPath, stderr, lsOutput)
		}

		// Verify mount immediately
		verifyMountCmd := fmt.Sprintf("mountpoint -q %s && echo 'OK'", lv.MountPath)
		verifyOut, _, err := e.conn.RunCommand(verifyMountCmd)
		if err != nil || strings.TrimSpace(verifyOut) != "OK" {
			return fmt.Errorf("mount verification failed for %s immediately after mount", lv.MountPath)
		}

		logger.Log.Infof("✓ Mounted %s to %s", lvPath, lv.MountPath)

		// Update fstab
		fstabEntry := fmt.Sprintf("UUID=%s %s %s defaults 0 0", uuid, lv.MountPath, lv.FSType)
		script := fmt.Sprintf(`
# Backup fstab
cp /etc/fstab /etc/fstab.backup.$(date +%%Y%%m%%d%%H%%M%%S)

# Add entry if not exists
if ! grep -q "%s" /etc/fstab; then
    echo "%s" >> /etc/fstab
fi
`, lv.MountPath, fstabEntry)
		_, stderr, err = e.conn.RunScript(script)
		if err != nil {
			logger.Log.Warnf("Failed to update fstab (stderr: %s): %v", stderr, err)
		} else {
			logger.Log.Infof("✓ Updated /etc/fstab for %s", lv.MountPath)
		}
	}

	logger.Log.Info("Step 5/5: Configuration completed")

	return nil
}

// verify verifies the LVM configuration
func (e *AutoExecutor) verify(plan *LVMPlan) error {
	logger.Log.Info("\nVerifying LVM configuration...")

	// Check VG
	stdout, _, err := e.conn.RunCommand(fmt.Sprintf("vgs --noheadings -o vg_name | grep -w %s", plan.VGName))
	if err != nil || strings.TrimSpace(stdout) != plan.VGName {
		return fmt.Errorf("volume group %s not found", plan.VGName)
	}
	logger.Log.Infof("✓ Volume group %s exists", plan.VGName)

	// Check each LV and mount
	for _, lv := range plan.LVs {
		lvPath := fmt.Sprintf("/dev/%s/%s", plan.VGName, lv.Name)

		// Check LV
		stdout, _, err := e.conn.RunCommand(fmt.Sprintf("lvs --noheadings -o lv_name %s | grep -w %s",
			plan.VGName, lv.Name))
		if err != nil || strings.TrimSpace(stdout) != lv.Name {
			return fmt.Errorf("logical volume %s not found", lv.Name)
		}

		// Check mount - use findmnt for more reliable checking
		stdout, stderr, err := e.conn.RunCommand(fmt.Sprintf("findmnt -n -o SOURCE %s", lv.MountPath))
		if err != nil {
			// If findmnt fails, try to get more details
			mountOutput, _, _ := e.conn.RunCommand("mount | grep " + lv.MountPath)
			dfOutput, _, _ := e.conn.RunCommand("df " + lv.MountPath)
			lsOutput, _, _ := e.conn.RunCommand("ls -la " + lv.MountPath)

			return fmt.Errorf("mount point %s not found or not mounted properly\n"+
				"  findmnt error: %s\n"+
				"  mount output: %s\n"+
				"  df output: %s\n"+
				"  ls output: %s",
				lv.MountPath, stderr, mountOutput, dfOutput, lsOutput)
		}

		mountedDevice := strings.TrimSpace(stdout)

		// LVM devices can be represented in two ways:
		// 1. /dev/vg-name/lv-name (symlink)
		// 2. /dev/mapper/vg--name-lv--name (actual device mapper path)
		// We need to check both forms
		expectedMapper := fmt.Sprintf("/dev/mapper/%s-%s",
			strings.ReplaceAll(plan.VGName, "-", "--"),
			strings.ReplaceAll(lv.Name, "-", "--"))

		isCorrectDevice := mountedDevice == lvPath || mountedDevice == expectedMapper
		if !isCorrectDevice {
			return fmt.Errorf("incorrect device mounted at %s: expected %s or %s, got %s",
				lv.MountPath, lvPath, expectedMapper, mountedDevice)
		}

		// Check space
		stdout, _, err = e.conn.RunCommand(fmt.Sprintf("df -h %s | tail -1 | awk '{print $2}'", lv.MountPath))
		if err != nil {
			return fmt.Errorf("failed to check space for %s", lv.MountPath)
		}
		availableSpace := strings.TrimSpace(stdout)

		logger.Log.Infof("✓ %s: mounted at %s (size: %s)", lv.Name, lv.MountPath, availableSpace)
	}

	logger.Log.Info("✓ LVM configuration verified successfully")
	return nil
}

// installStoragePackages uploads and installs storage packages (NFS + LVM) from local tar.gz archive
func installStoragePackages(conn scope.SSHConnection, isRHEL bool, packageFile, packageDir string) error {
	// Check if packages are already installed
	if isRHEL {
		// Check for lvm2 on RHEL-based systems
		stdout, _, _ := conn.RunCommand("rpm -q lvm2 2>/dev/null")
		if stdout != "" && !strings.Contains(stdout, "not installed") {
			logger.Log.Info("✓ LVM packages already installed")
			return nil
		}
	} else {
		// Check for lvm2 on Ubuntu
		stdout, _, _ := conn.RunCommand("dpkg -l lvm2 2>/dev/null | grep -q '^ii' && echo 'installed'")
		if strings.Contains(stdout, "installed") {
			logger.Log.Info("✓ LVM packages already installed")
			return nil
		}
	}

	// Local package path (from offline-packages directory)
	localPackagePath := fmt.Sprintf("./offline-packages/%s", packageFile)

	// Remote package path in /tmp
	remotePackagePath := fmt.Sprintf("/tmp/%s", packageFile)

	// Upload package file to remote host
	logger.Log.Infof("Uploading package %s to remote host...", packageFile)
	if err := conn.Upload(localPackagePath, remotePackagePath); err != nil {
		return fmt.Errorf("failed to upload package: %w", err)
	}
	logger.Log.Info("✓ Package uploaded")

	// Extract package in /tmp
	logger.Log.Debug("Extracting packages...")
	extractCmd := fmt.Sprintf("cd /tmp && tar -xzf %s", packageFile)
	_, stderr, err := conn.RunCommand(extractCmd)
	if err != nil {
		return fmt.Errorf("failed to extract package: %s", stderr)
	}
	logger.Log.Debug("✓ Packages extracted")

	// Install packages
	logger.Log.Debug("Installing packages...")
	var installCmd string
	if isRHEL {
		// For CentOS/RHEL: use rpm to install all .rpm files
		installCmd = fmt.Sprintf("cd /tmp/%s && rpm -Uvh --replacepkgs *.rpm 2>&1 || true", packageDir)
	} else {
		// For Ubuntu: use dpkg to install all .deb files
		installCmd = fmt.Sprintf("cd /tmp/%s && dpkg -i *.deb 2>&1 || true", packageDir)
	}

	stdout, stderr, err := conn.RunCommand(installCmd)
	if err != nil {
		logger.Log.Debugf("Package installation had warnings: %s", stderr)
		// Don't fail - some packages might already be installed
	}

	if stdout != "" {
		logger.Log.Debugf("Install output: %s", stdout)
	}

	// Fix any missing dependencies (best effort)
	if !isRHEL {
		logger.Log.Debug("Fixing any missing dependencies...")
		conn.RunCommand("apt-get install -f -y 2>&1 || true")
	}

	// Clean up extracted directory and tar file
	conn.RunCommand(fmt.Sprintf("rm -rf /tmp/%s %s", packageDir, remotePackagePath))

	logger.Log.Debug("✓ Packages installed")
	return nil
}
