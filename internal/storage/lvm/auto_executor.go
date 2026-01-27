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
	conn     scope.SSHConnection
	config   *v1alpha1.LVMConfig
	cluster  *v1alpha1.Cluster
	hostName string // Current host name for per-node device configuration
}

// NewAutoExecutor creates a new auto executor
func NewAutoExecutor(conn scope.SSHConnection, cluster *v1alpha1.Cluster, hostName string) *AutoExecutor {
	return &AutoExecutor{
		conn:     conn,
		config:   &cluster.Storage.LVM,
		cluster:  cluster,
		hostName: hostName,
	}
}

// AutoExecute executes the complete auto-configuration process
func (e *AutoExecutor) AutoExecute() error {
	logger.Log.Infof("[%s] === Starting LVM Auto-Configuration ===", e.hostName)

	// Step 1: Check prerequisites
	if err := e.checkPrerequisites(); err != nil {
		return fmt.Errorf("prerequisite check failed: %w", err)
	}

	// Step 2: Check for per-node device configuration (required)
	if len(e.config.NodeDevices) == 0 {
		return fmt.Errorf("nodeDevices is required when LVM is enabled")
	}

	devices, ok := e.config.NodeDevices[e.hostName]
	if !ok || len(devices) == 0 {
		// Node not in nodeDevices, skip LVM configuration for this node
		logger.Log.Infof("[%s] No devices configured for this node, skipping LVM configuration", e.hostName)
		return nil
	}

	// Step 3: Check if LVM is already configured and working
	// This handles the case where a previous installation was interrupted after LVM setup
	vgName := "vg-rainbond" // Default VG name used by planner

	existingStatus := e.checkExistingLVMSetup(vgName)
	if existingStatus.isFullyConfigured {
		logger.Log.Infof("[%s] ✓ LVM is already fully configured and working, skipping", e.hostName)
		return nil
	}

	// If VG exists with active LVs, we cannot safely reconfigure
	if existingStatus.vgExists && existingStatus.hasActiveLVs {
		logger.Log.Infof("[%s] ✓ LVM VG %s exists with active LVs, checking if additional configuration needed...", e.hostName, vgName)

		// Check each expected LV
		allLVsReady := true
		for _, lvInfo := range existingStatus.lvStatus {
			if !lvInfo.exists {
				allLVsReady = false
				logger.Log.Infof("[%s]   - LV %s: not exists, needs creation", e.hostName, lvInfo.name)
			} else if !lvInfo.mounted {
				allLVsReady = false
				logger.Log.Infof("[%s]   - LV %s: exists but not mounted", e.hostName, lvInfo.name)
			} else {
				logger.Log.Infof("[%s]   - LV %s: ✓ exists and mounted at %s", e.hostName, lvInfo.name, lvInfo.mountPath)
			}
		}

		if allLVsReady {
			logger.Log.Infof("[%s] ✓ All LVs are configured and mounted, skipping LVM configuration", e.hostName)
			return nil
		}

		// Some LVs need work but VG exists - handle incrementally
		return e.handleIncrementalLVMSetup(vgName, existingStatus)
	}

	// Step 4: Scan disks for fresh installation
	logger.Log.Infof("[%s] Using nodeDevices configuration: %v", e.hostName, devices)
	scanner := NewScanner(e.conn)
	availableDisks, err := e.getSpecifiedDevices(scanner, devices)
	if err != nil {
		return err
	}

	// Step 5: Create plan
	planner := NewPlanner(e.config)
	plan, err := planner.AutoPlan(availableDisks)
	if err != nil {
		return fmt.Errorf("planning failed: %w", err)
	}

	// Validate plan
	if err := planner.ValidatePlan(plan); err != nil {
		return fmt.Errorf("plan validation failed: %w", err)
	}

	// Step 6: Check existing mounts and filter out occupied mount points
	plan, err = e.checkAndFilterExistingMounts(plan)
	if err != nil {
		return fmt.Errorf("mount point check failed: %w", err)
	}

	// If all LVs were filtered out, skip LVM configuration
	if len(plan.LVs) == 0 {
		logger.Log.Infof("[%s] All mount points are already in use with data, skipping LVM configuration", e.hostName)
		return nil
	}

	PrintPlanWithHost(plan, e.hostName)

	// Step 7: User confirmation
	confirmed, err := PromptConfirmationWithHost(plan, e.hostName)
	if err != nil {
		return err
	}
	if !confirmed {
		logger.Log.Infof("[%s] LVM configuration cancelled by user", e.hostName)
		return nil
	}

	// Step 8: Execute plan
	if err := e.executePlan(plan); err != nil {
		return fmt.Errorf("execution failed: %w", err)
	}

	// Step 9: Verify
	if err := e.verify(plan); err != nil {
		return fmt.Errorf("verification failed: %w", err)
	}

	logger.Log.Infof("[%s] === LVM Auto-Configuration Completed Successfully ===", e.hostName)
	return nil
}

// lvStatusInfo holds the status of a logical volume
type lvStatusInfo struct {
	name      string
	exists    bool
	mounted   bool
	mountPath string
}

// existingLVMStatus holds the status of existing LVM configuration
type existingLVMStatus struct {
	vgExists          bool
	hasActiveLVs      bool
	isFullyConfigured bool
	lvStatus          []lvStatusInfo
}

// checkExistingLVMSetup checks if LVM is already configured
func (e *AutoExecutor) checkExistingLVMSetup(vgName string) existingLVMStatus {
	status := existingLVMStatus{}

	// Check if VG exists
	stdout, _, err := e.conn.RunCommand(fmt.Sprintf("vgs --noheadings -o vg_name %s 2>/dev/null", vgName))
	if err != nil || strings.TrimSpace(stdout) == "" {
		return status // VG doesn't exist
	}
	status.vgExists = true

	// Get expected LV names and mount paths from config
	expectedLVs := []struct {
		name      string
		mountPath string
	}{
		{"lv-rke2", "/var/lib/rancher/rke2"},
		{"lv-rainbond", "/opt/rainbond"},
	}

	allMounted := true
	for _, expected := range expectedLVs {
		lvInfo := lvStatusInfo{
			name:      expected.name,
			mountPath: expected.mountPath,
		}

		// Check if LV exists by checking device file
		lvPath := fmt.Sprintf("/dev/%s/%s", vgName, expected.name)
		stdout, _, err := e.conn.RunCommand(fmt.Sprintf("test -e %s && echo 'exists'", lvPath))
		if err == nil && strings.TrimSpace(stdout) == "exists" {
			lvInfo.exists = true
			status.hasActiveLVs = true

			// Check if mounted at expected path
			stdout, _, err := e.conn.RunCommand(fmt.Sprintf("findmnt -n -o SOURCE %s 2>/dev/null", expected.mountPath))
			mountedDevice := strings.TrimSpace(stdout)
			expectedMapper := fmt.Sprintf("/dev/mapper/%s-%s",
				strings.ReplaceAll(vgName, "-", "--"),
				strings.ReplaceAll(expected.name, "-", "--"))

			if err == nil && (mountedDevice == lvPath || mountedDevice == expectedMapper) {
				lvInfo.mounted = true
			} else {
				allMounted = false
			}
		} else {
			allMounted = false
		}

		status.lvStatus = append(status.lvStatus, lvInfo)
	}

	status.isFullyConfigured = status.vgExists && status.hasActiveLVs && allMounted
	return status
}

// handleIncrementalLVMSetup handles the case where VG exists but some LVs need work
func (e *AutoExecutor) handleIncrementalLVMSetup(vgName string, status existingLVMStatus) error {
	logger.Log.Infof("[%s] Performing incremental LVM setup...", e.hostName)

	for _, lvInfo := range status.lvStatus {
		if lvInfo.exists && lvInfo.mounted {
			// Already good
			continue
		}

		lvPath := fmt.Sprintf("/dev/%s/%s", vgName, lvInfo.name)

		if !lvInfo.exists {
			// Need to create LV - but we need size info
			// For now, skip and log warning
			logger.Log.Warnf("[%s] LV %s does not exist but VG is in use. Manual intervention may be required.", e.hostName, lvInfo.name)
			continue
		}

		if lvInfo.exists && !lvInfo.mounted {
			// LV exists but not mounted - try to mount it
			logger.Log.Infof("[%s] Mounting existing LV %s to %s...", e.hostName, lvInfo.name, lvInfo.mountPath)

			// Create mount point
			_, _, _ = e.conn.RunCommand(fmt.Sprintf("mkdir -p %s", lvInfo.mountPath))

			// Check if filesystem exists
			stdout, _, _ := e.conn.RunCommand(fmt.Sprintf("blkid -o value -s TYPE %s 2>/dev/null", lvPath))
			fsType := strings.TrimSpace(stdout)

			if fsType == "" {
				// No filesystem, need to format
				logger.Log.Infof("[%s] Formatting %s as xfs...", e.hostName, lvPath)
				_, stderr, err := e.conn.RunCommand(fmt.Sprintf("mkfs.xfs -f %s", lvPath))
				if err != nil {
					logger.Log.Warnf("[%s] Failed to format %s: %s", e.hostName, lvPath, stderr)
					continue
				}
				fsType = "xfs"
			}

			// Mount
			_, stderr, err := e.conn.RunCommand(fmt.Sprintf("mount %s %s", lvPath, lvInfo.mountPath))
			if err != nil {
				logger.Log.Warnf("[%s] Failed to mount %s to %s: %s", e.hostName, lvPath, lvInfo.mountPath, stderr)
				continue
			}

			// Update fstab
			stdout, _, _ = e.conn.RunCommand(fmt.Sprintf("blkid -s UUID -o value %s", lvPath))
			uuid := strings.TrimSpace(stdout)
			if uuid != "" {
				fstabEntry := fmt.Sprintf("UUID=%s %s %s defaults 0 0", uuid, lvInfo.mountPath, fsType)
				script := fmt.Sprintf(`
if ! grep -q "%s" /etc/fstab; then
    echo "%s" >> /etc/fstab
fi
`, lvInfo.mountPath, fstabEntry)
				e.conn.RunScript(script)
			}

			logger.Log.Infof("[%s] ✓ Mounted %s to %s", e.hostName, lvPath, lvInfo.mountPath)
		}
	}

	logger.Log.Infof("[%s] ✓ Incremental LVM setup completed", e.hostName)
	return nil
}

// checkPrerequisites checks if LVM tools are installed
func (e *AutoExecutor) checkPrerequisites() error {
	logger.Log.Infof("[%s] Installing LVM packages...", e.hostName)

	// Try yum first, then apt
	installScript := `
# Try yum (RHEL/CentOS)
if command -v yum &>/dev/null; then
    yum install -y lvm2 xfsprogs
# Try apt (Ubuntu/Debian)
elif command -v apt-get &>/dev/null; then
    apt-get update -qq
    apt-get install -y lvm2 xfsprogs
fi
`
	_, _, installErr := e.conn.RunScript(installScript)
	if installErr != nil {
		logger.Log.Warnf("[%s] Auto-install failed, please ensure LVM packages are manually installed:", e.hostName)
		logger.Log.Infof("[%s]   - CentOS/RHEL: yum install -y lvm2 xfsprogs", e.hostName)
		logger.Log.Infof("[%s]   - Ubuntu: apt install -y lvm2 xfsprogs", e.hostName)
	}

	// Verify LVM tools are available
	_, _, err := e.conn.RunCommand("command -v lvm && command -v mkfs.xfs")
	if err != nil {
		return fmt.Errorf("LVM tools not available, please install lvm2 and xfsprogs manually")
	}

	logger.Log.Infof("[%s] ✓ LVM prerequisites ready", e.hostName)
	return nil
}

// getSpecifiedDevices gets disk info for user-specified devices (trusts user input)
func (e *AutoExecutor) getSpecifiedDevices(scanner *Scanner, devicePaths []string) ([]*DiskInfo, error) {
	var disks []*DiskInfo
	for _, devicePath := range devicePaths {
		disk, err := scanner.GetDiskInfo(devicePath)
		if err != nil {
			return nil, fmt.Errorf("specified device %s: %w", devicePath, err)
		}
		disks = append(disks, disk)
		logger.Log.Infof("[%s] Device %s: %s (will be wiped and used for LVM)", e.hostName, devicePath, disk.SizeHuman)
	}
	return disks, nil
}

// checkAndFilterExistingMounts checks if mount points are already in use and filters them out
func (e *AutoExecutor) checkAndFilterExistingMounts(plan *LVMPlan) (*LVMPlan, error) {
	logger.Log.Infof("[%s] Checking existing mount points...", e.hostName)

	var filteredLVs []LVPlan
	var skippedMounts []string

	for _, lv := range plan.LVs {
		// First check if directory exists
		checkDirCmd := fmt.Sprintf("test -d %s && echo 'exists'", lv.MountPath)
		dirExists, _, _ := e.conn.RunCommand(checkDirCmd)
		dirExists = strings.TrimSpace(dirExists)

		// Check if mount point is already mounted
		checkMountCmd := fmt.Sprintf("mountpoint -q %s 2>/dev/null", lv.MountPath)
		_, _, mountErr := e.conn.RunCommand(checkMountCmd)
		isMounted := mountErr == nil

		// If directory doesn't exist, can proceed
		if dirExists != "exists" {
			filteredLVs = append(filteredLVs, lv)
			continue
		}

		// Directory exists, check if it has data
		checkDataCmd := fmt.Sprintf("ls -A %s 2>/dev/null | head -5 | wc -l", lv.MountPath)
		stdout, _, _ := e.conn.RunCommand(checkDataCmd)
		fileCount := strings.TrimSpace(stdout)
		hasData := fileCount != "0" && fileCount != ""

		if hasData {
			// Has data, skip this mount point regardless of mount status
			if isMounted {
				logger.Log.Warnf("[%s] ⚠️  %s is mounted and contains data, skipping", e.hostName, lv.MountPath)
				// Get mount source for user information
				sourceCmd := fmt.Sprintf("findmnt -n -o SOURCE %s 2>/dev/null", lv.MountPath)
				source, _, _ := e.conn.RunCommand(sourceCmd)
				source = strings.TrimSpace(source)
				if source != "" {
					logger.Log.Infof("[%s]    Currently mounted from: %s", e.hostName, source)
				}
			} else {
				logger.Log.Warnf("[%s] ⚠️  %s exists on system disk and contains data, skipping", e.hostName, lv.MountPath)
				logger.Log.Infof("[%s]    (Mounting LVM here would hide existing data)", e.hostName)
			}

			// Show some files for reference
			listCmd := fmt.Sprintf("ls -la %s 2>/dev/null | head -5", lv.MountPath)
			listing, _, _ := e.conn.RunCommand(listCmd)
			if listing != "" {
				logger.Log.Debugf("[%s]    Contents preview: %s", e.hostName, listing)
			}

			skippedMounts = append(skippedMounts, lv.MountPath)
		} else {
			// No data
			if isMounted {
				// Mounted but empty, can proceed (will unmount first)
				logger.Log.Infof("[%s] %s is mounted but empty, will be reconfigured", e.hostName, lv.MountPath)
			} else {
				// Directory exists but empty and not mounted, can proceed
				logger.Log.Infof("[%s] %s exists but is empty, will be used for LVM mount", e.hostName, lv.MountPath)
			}
			filteredLVs = append(filteredLVs, lv)
		}
	}

	// Summary of skipped mounts
	if len(skippedMounts) > 0 {
		logger.Log.Warnf("[%s] ⚠️  The following mount points were skipped (already in use with data):", e.hostName)
		for _, mp := range skippedMounts {
			logger.Log.Warnf("[%s]    - %s", e.hostName, mp)
		}
		logger.Log.Infof("[%s]    To use LVM for these paths, please backup and unmount them first.", e.hostName)
	}

	// Update plan with filtered LVs
	filteredPlan := &LVMPlan{
		Devices: plan.Devices,
		VGName:  plan.VGName,
		LVs:     filteredLVs,
	}

	// Recalculate total size for filtered LVs
	var totalSize uint64
	for _, lv := range filteredLVs {
		totalSize += lv.Size
	}
	filteredPlan.TotalSize = totalSize

	return filteredPlan, nil
}

// executePlan executes the LVM configuration plan
func (e *AutoExecutor) executePlan(plan *LVMPlan) error {
	logger.Log.Infof("[%s] Executing LVM configuration...", e.hostName)

	// Step 1: Wipe signatures and create physical volumes
	logger.Log.Infof("[%s] Step 1/5: Creating physical volumes...", e.hostName)
	for _, device := range plan.Devices {
		// Clean up existing LVM structures if any
		logger.Log.Infof("[%s] Cleaning up existing LVM on %s...", e.hostName, device)

		// Check if device is already a PV and get its VG
		stdout, _, _ := e.conn.RunCommand(fmt.Sprintf("pvs --noheadings -o vg_name %s 2>/dev/null", device))
		vgName := strings.TrimSpace(stdout)

		if vgName != "" {
			// Device is in a VG, need to remove LVs, VG, then PV
			logger.Log.Infof("[%s] Device %s is in VG %s, removing...", e.hostName, device, vgName)

			// Get all LVs in this VG and remove them
			lvOutput, _, _ := e.conn.RunCommand(fmt.Sprintf("lvs --noheadings -o lv_name %s 2>/dev/null", vgName))
			for _, lvName := range strings.Fields(lvOutput) {
				lvPath := fmt.Sprintf("/dev/%s/%s", vgName, lvName)
				// Unmount if mounted
				e.conn.RunCommand(fmt.Sprintf("umount %s 2>/dev/null", lvPath))
				// Remove LV
				e.conn.RunCommand(fmt.Sprintf("lvremove -y %s 2>/dev/null", lvPath))
			}

			// Remove VG
			e.conn.RunCommand(fmt.Sprintf("vgremove -y %s 2>/dev/null", vgName))
		}

		// Remove PV if exists
		e.conn.RunCommand(fmt.Sprintf("pvremove -y -ff %s 2>/dev/null", device))

		// Wipe any remaining signatures
		logger.Log.Infof("[%s] Wiping signatures on %s...", e.hostName, device)
		_, _, _ = e.conn.RunCommand(fmt.Sprintf("wipefs -a -f %s 2>/dev/null", device))

		// Create PV
		logger.Log.Infof("[%s] Creating PV on %s...", e.hostName, device)
		_, stderr, err := e.conn.RunCommand(fmt.Sprintf("pvcreate -y -ff %s", device))
		if err != nil {
			return fmt.Errorf("failed to create PV on %s (stderr: %s): %w", device, stderr, err)
		}
		logger.Log.Infof("[%s] ✓ Created PV: %s", e.hostName, device)
	}

	// Step 2: Create volume group
	logger.Log.Infof("[%s] Step 2/5: Creating volume group...", e.hostName)
	vgcreateCmd := fmt.Sprintf("vgcreate %s %s", plan.VGName, strings.Join(plan.Devices, " "))
	_, stderr, err := e.conn.RunCommand(vgcreateCmd)
	if err != nil {
		return fmt.Errorf("failed to create VG (stderr: %s): %w", stderr, err)
	}
	logger.Log.Infof("[%s] ✓ Created VG: %s", e.hostName, plan.VGName)

	// Step 3: Create logical volumes
	logger.Log.Infof("[%s] Step 3/5: Creating logical volumes...", e.hostName)
	for _, lv := range plan.LVs {
		logger.Log.Infof("[%s] Creating LV: %s (%s)...", e.hostName, lv.Name, lv.SizeStr)
		// Use -y to auto-confirm wiping existing signatures, -W y to wipe signatures
		lvcreateCmd := fmt.Sprintf("lvcreate -y -W y -L %dB -n %s %s",
			lv.Size, lv.Name, plan.VGName)
		_, stderr, err := e.conn.RunCommand(lvcreateCmd)
		if err != nil {
			return fmt.Errorf("failed to create LV %s (stderr: %s): %w", lv.Name, stderr, err)
		}
		logger.Log.Infof("[%s] ✓ Created LV: %s (%s)", e.hostName, lv.Name, lv.SizeStr)
	}

	// Step 4: Format and mount
	logger.Log.Infof("[%s] Step 4/5: Formatting and mounting filesystems...", e.hostName)
	for _, lv := range plan.LVs {
		lvPath := fmt.Sprintf("/dev/%s/%s", plan.VGName, lv.Name)

		// Format
		logger.Log.Infof("[%s] Formatting %s as %s...", e.hostName, lvPath, lv.FSType)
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
		logger.Log.Infof("[%s] Creating mount point %s...", e.hostName, lv.MountPath)
		_, stderr, err = e.conn.RunCommand(fmt.Sprintf("mkdir -p %s", lv.MountPath))
		if err != nil {
			return fmt.Errorf("failed to create mount point %s (stderr: %s): %w", lv.MountPath, stderr, err)
		}

		// Check if already mounted (cleanup if needed)
		checkMountCmd := fmt.Sprintf("mountpoint -q %s", lv.MountPath)
		_, _, err = e.conn.RunCommand(checkMountCmd)
		if err == nil {
			// Already mounted, unmount first
			logger.Log.Warnf("[%s] Mount point %s already mounted, unmounting first...", e.hostName, lv.MountPath)
			_, _, _ = e.conn.RunCommand(fmt.Sprintf("umount %s", lv.MountPath))
		}

		// Mount
		logger.Log.Infof("[%s] Mounting %s to %s...", e.hostName, lvPath, lv.MountPath)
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

		logger.Log.Infof("[%s] ✓ Mounted %s to %s", e.hostName, lvPath, lv.MountPath)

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
			logger.Log.Warnf("[%s] Failed to update fstab (stderr: %s): %v", e.hostName, stderr, err)
		} else {
			logger.Log.Infof("[%s] ✓ Updated /etc/fstab for %s", e.hostName, lv.MountPath)
		}
	}

	logger.Log.Infof("[%s] Step 5/5: Configuration completed", e.hostName)

	return nil
}

// verify verifies the LVM configuration
func (e *AutoExecutor) verify(plan *LVMPlan) error {
	logger.Log.Infof("[%s] Verifying LVM configuration...", e.hostName)

	// Check VG
	stdout, _, err := e.conn.RunCommand(fmt.Sprintf("vgs --noheadings -o vg_name | grep -w %s", plan.VGName))
	if err != nil || strings.TrimSpace(stdout) != plan.VGName {
		return fmt.Errorf("volume group %s not found", plan.VGName)
	}
	logger.Log.Infof("[%s] ✓ Volume group %s exists", e.hostName, plan.VGName)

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

		logger.Log.Infof("[%s] ✓ %s: mounted at %s (size: %s)", e.hostName, lv.Name, lv.MountPath, availableSpace)
	}

	logger.Log.Infof("[%s] ✓ LVM configuration verified successfully", e.hostName)
	return nil
}
