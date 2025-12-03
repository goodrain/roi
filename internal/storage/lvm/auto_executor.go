package lvm

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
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

	// TODO: Automatic package installation is disabled for now
	// Users need to manually install lvm2, xfsprogs
	// Uncomment below when automatic installation is ready

	// // Detect OS type
	// osID, _, _ := e.conn.RunCommand("cat /etc/os-release | grep '^ID=' | cut -d'=' -f2 | tr -d '\"'")
	// osID = strings.TrimSpace(osID)

	// var isRHEL bool
	// var packageFile string
	// var packageDir string

	// // Determine OS type and package info (same package as NFS - includes LVM tools)
	// if osID == "centos" || osID == "rhel" || osID == "rocky" || osID == "almalinux" || osID == "anolis" || osID == "alinux" || osID == "alios" || osID == "fedora" {
	// 	isRHEL = true
	// 	packageFile = "centos-nfs-lvm-packages.tar.gz"
	// 	packageDir = "centos-nfs-lvm-packages"
	// 	logger.Log.Debug("Detected RHEL-based system")
	// } else {
	// 	isRHEL = false
	// 	packageFile = "ubuntu-nfs-lvm-packages.tar.gz"
	// 	packageDir = "ubuntu-nfs-lvm-packages"
	// 	logger.Log.Debug("Detected Ubuntu system")
	// }

	// // Install LVM packages (lvm2, xfsprogs are in the same package as NFS)
	// logger.Log.Info("Installing LVM tools...")
	// if err := installStoragePackages(e.conn, isRHEL, packageFile, packageDir); err != nil {
	// 	return fmt.Errorf("failed to install LVM packages: %w", err)
	// }

	logger.Log.Info("⚠️  Automatic LVM package installation is disabled")
	logger.Log.Info("Please ensure LVM packages are manually installed:")
	logger.Log.Info("  - CentOS/RHEL: yum install -y lvm2 xfsprogs")
	logger.Log.Info("  - Ubuntu: apt install -y lvm2 xfsprogs")

	logger.Log.Info("✓ LVM prerequisites check completed (package installation skipped)")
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

// detectOSInfo 检测目标服务器的操作系统信息
// 返回：osType ("ubuntu" 或 "centos"), osVersion ("22.04", "24.04", "stream-8", "stream-9"), arch ("amd64" 或 "arm64")
func detectOSInfo(conn scope.SSHConnection) (osType, osVersion, arch string, err error) {
	// 检测架构
	archOutput, _, err := conn.RunCommand("uname -m")
	if err != nil {
		return "", "", "", fmt.Errorf("failed to detect architecture: %w", err)
	}
	archOutput = strings.TrimSpace(archOutput)

	// 标准化架构名称
	switch archOutput {
	case "x86_64", "amd64":
		arch = "amd64"
	case "aarch64", "arm64":
		arch = "arm64"
	default:
		return "", "", "", fmt.Errorf("unsupported architecture: %s (only amd64 and arm64 are supported)", archOutput)
	}

	// 检测操作系统
	osIDOutput, _, _ := conn.RunCommand("cat /etc/os-release | grep '^ID=' | cut -d'=' -f2 | tr -d '\"'")
	osID := strings.TrimSpace(osIDOutput)

	versionIDOutput, _, _ := conn.RunCommand("cat /etc/os-release | grep '^VERSION_ID=' | cut -d'=' -f2 | tr -d '\"'")
	versionID := strings.TrimSpace(versionIDOutput)

	// 判断操作系统类型和版本
	if osID == "ubuntu" {
		osType = "ubuntu"
		osVersion = versionID // "22.04" or "24.04"
	} else if osID == "centos" {
		osType = "centos"
		// 对于 CentOS Stream，需要特殊处理
		// CentOS Stream 8: VERSION_ID="8"
		// CentOS Stream 9: VERSION_ID="9"
		if versionID == "8" || versionID == "9" {
			osVersion = fmt.Sprintf("stream-%s", versionID)
		} else {
			return "", "", "", fmt.Errorf("unsupported CentOS version: %s (only CentOS Stream 8 and 9 are supported)", versionID)
		}
	} else {
		return "", "", "", fmt.Errorf("unsupported OS: %s (only Ubuntu and CentOS are supported)", osID)
	}

	return osType, osVersion, arch, nil
}

// installStoragePackages uploads and installs storage packages (NFS + LVM) from local tar.gz archive
func installStoragePackages(conn scope.SSHConnection, isRHEL bool, packageFile, packageDir string) error {
	// 1. 检测目标服务器的操作系统信息
	osType, osVersion, arch, err := detectOSInfo(conn)
	if err != nil {
		return fmt.Errorf("failed to detect OS info: %w", err)
	}

	logger.Log.Infof("Detected OS: %s %s (%s)", osType, osVersion, arch)

	// 2. 检查操作系统版本是否支持
	if !packages.IsOSVersionSupported(osType, osVersion) {
		return fmt.Errorf("❌ Unsupported OS version: %s %s\n\n"+
			"Supported versions:\n"+
			"  - Ubuntu: 22.04, 24.04\n"+
			"  - CentOS Stream: 8, 9\n\n"+
			"NFS/LVM packages are OS-version specific and must match exactly.\n"+
			"Please manually install nfs-utils, rpcbind, lvm2, and xfsprogs on this system,\n"+
			"or use a supported OS version.\n",
			osType, osVersion)
	}

	// 3. Check if packages are already installed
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

	// 4. 获取对应的包 URL 和本地路径
	downloadURL, localPath := packages.GetNFSLVMPackageURL(osType, osVersion, arch)
	localPackagePath := fmt.Sprintf("./offline-packages/%s", localPath)

	logger.Log.Infof("Using package: %s", localPath)

	// 确定远程包文件名（从 localPath 中提取文件名）
	parts := strings.Split(localPath, "/")
	remoteFileName := parts[len(parts)-1]
	remotePackagePath := fmt.Sprintf("/tmp/%s", remoteFileName)

	// 确定解压后的目录名（去掉 .tar.gz 后缀）
	remoteDirName := strings.TrimSuffix(remoteFileName, ".tar.gz")

	// 5. Upload package file to remote host
	logger.Log.Infof("Uploading package %s to remote host...", remoteFileName)
	if err := conn.Upload(localPackagePath, remotePackagePath); err != nil {
		// 提供更详细的错误信息，包括如何手动下载
		return fmt.Errorf("failed to upload package: %w\n\n"+
			"Package not found locally. Please download it first:\n"+
			"  wget %s -O %s\n", err, downloadURL, localPackagePath)
	}
	logger.Log.Info("✓ Package uploaded")

	// 6. Extract package in /tmp
	logger.Log.Debug("Extracting packages...")
	extractCmd := fmt.Sprintf("cd /tmp && tar -xzf %s", remoteFileName)
	_, stderr, err := conn.RunCommand(extractCmd)
	if err != nil {
		return fmt.Errorf("failed to extract package: %s", stderr)
	}
	logger.Log.Debug("✓ Packages extracted")

	// 7. Install packages
	logger.Log.Debug("Installing packages...")
	var installCmd string
	if isRHEL {
		// For CentOS/RHEL: use yum localinstall to handle dependencies
		installCmd = fmt.Sprintf("cd /tmp/%s && yum localinstall -y *.rpm 2>&1", remoteDirName)
	} else {
		// For Ubuntu: use dpkg to install all .deb files
		installCmd = fmt.Sprintf("cd /tmp/%s && dpkg -i *.deb 2>&1", remoteDirName)
	}

	stdout, stderr, err := conn.RunCommand(installCmd)
	logger.Log.Debugf("Install output:\n%s", stdout)
	if err != nil && stderr != "" {
		logger.Log.Debugf("Package installation stderr: %s", stderr)

		// If yum failed, try rpm with nodeps as fallback
		if isRHEL {
			logger.Log.Debug("Retrying with rpm --nodeps...")
			installCmd = fmt.Sprintf("cd /tmp/%s && rpm -Uvh --replacepkgs --nodeps *.rpm 2>&1", remoteDirName)
			stdout, _, _ = conn.RunCommand(installCmd)
			logger.Log.Debugf("Retry output:\n%s", stdout)
		}
	}

	// 8. Fix any missing dependencies (best effort)
	if !isRHEL {
		logger.Log.Debug("Fixing any missing dependencies...")
		conn.RunCommand("apt-get install -f -y 2>&1 || true")
	}

	// 9. Verify installation
	logger.Log.Debug("Verifying LVM installation...")
	verifyCmd := "command -v lvm && command -v mkfs.xfs"
	stdout, _, err = conn.RunCommand(verifyCmd)
	if err != nil || stdout == "" {
		return fmt.Errorf("LVM installation verification failed: lvm or mkfs.xfs command not found")
	}

	// 10. Clean up extracted directory and tar file
	conn.RunCommand(fmt.Sprintf("rm -rf /tmp/%s %s", remoteDirName, remotePackagePath))

	logger.Log.Debug("✓ Packages installed and verified")
	return nil
}
