package lvm

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// FlexibleUint64 can unmarshal from both string and number JSON values
type FlexibleUint64 uint64

func (f *FlexibleUint64) UnmarshalJSON(data []byte) error {
	// Try to unmarshal as number first
	var num uint64
	if err := json.Unmarshal(data, &num); err == nil {
		*f = FlexibleUint64(num)
		return nil
	}

	// Try to unmarshal as string
	var str string
	if err := json.Unmarshal(data, &str); err == nil {
		num, err := strconv.ParseUint(str, 10, 64)
		if err != nil {
			return fmt.Errorf("cannot parse size string %q: %w", str, err)
		}
		*f = FlexibleUint64(num)
		return nil
	}

	return fmt.Errorf("cannot unmarshal %s into FlexibleUint64", string(data))
}

// DiskInfo represents information about a disk
type DiskInfo struct {
	Name       string  // Device name (e.g., sdb)
	Path       string  // Device path (e.g., /dev/sdb)
	Size       uint64  // Size in bytes
	SizeHuman  string  // Human readable size (e.g., "500G")
	Type       string  // Device type (disk, part, lvm, etc.)
	Mountpoint string  // Mount point if mounted
	FSType     string  // Filesystem type
	IsAvailable bool   // Whether the disk is available for LVM
	Reason     string  // Reason if not available
}

// Scanner scans and analyzes available disks
type Scanner struct {
	conn scope.SSHConnection
}

// NewScanner creates a new disk scanner
func NewScanner(conn scope.SSHConnection) *Scanner {
	return &Scanner{conn: conn}
}

// ScanAvailableDisks scans and returns all available disks for LVM
func (s *Scanner) ScanAvailableDisks() ([]*DiskInfo, error) {
	logger.Log.Info("Scanning available disks...")

	// Get all block devices using lsblk
	stdout, stderr, err := s.conn.RunCommand("lsblk -J -b -o NAME,SIZE,TYPE,MOUNTPOINT,FSTYPE")
	if err != nil {
		logger.Log.Errorf("Failed to list block devices - stderr: %s", stderr)
		return nil, fmt.Errorf("failed to list block devices: %w", err)
	}

	// Parse lsblk JSON output
	// Note: Size uses FlexibleUint64 to handle both string and number formats
	// (different lsblk versions output size differently even with -b flag)
	var lsblkOutput struct {
		BlockDevices []struct {
			Name       string         `json:"name"`
			Size       FlexibleUint64 `json:"size"`
			Type       string         `json:"type"`
			Mountpoint string         `json:"mountpoint"`
			FSType     string         `json:"fstype"`
			Children   []struct {
				Name       string `json:"name"`
				Type       string `json:"type"`
				Mountpoint string `json:"mountpoint"`
			} `json:"children"`
		} `json:"blockdevices"`
	}

	if err := json.Unmarshal([]byte(stdout), &lsblkOutput); err != nil {
		return nil, fmt.Errorf("failed to parse lsblk output: %w", err)
	}

	var disks []*DiskInfo

	// Analyze each disk
	for _, dev := range lsblkOutput.BlockDevices {
		// Only process disk type devices
		if dev.Type != "disk" {
			continue
		}

		disk := &DiskInfo{
			Name:       dev.Name,
			Path:       "/dev/" + dev.Name,
			Type:       dev.Type,
			Mountpoint: dev.Mountpoint,
			FSType:     dev.FSType,
			Size:       uint64(dev.Size),
			SizeHuman:  formatSize(uint64(dev.Size)),
		}

		// Check if disk is available
		disk.IsAvailable, disk.Reason = s.checkDiskAvailability(disk, dev.Children)

		disks = append(disks, disk)
	}

	return disks, nil
}

// checkDiskAvailability checks if a disk is available for LVM (used in auto-scan mode)
func (s *Scanner) checkDiskAvailability(disk *DiskInfo, children []struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Mountpoint string `json:"mountpoint"`
}) (bool, string) {
	// Minimum size check (100GB)
	const minSize = 100 * 1024 * 1024 * 1024 // 100GB in bytes
	if disk.Size < minSize {
		return false, "too small (minimum 100GB required)"
	}

	// Check if disk has mountpoint
	if disk.Mountpoint != "" {
		return false, fmt.Sprintf("already mounted at %s", disk.Mountpoint)
	}

	// Check if disk has filesystem
	if disk.FSType != "" {
		return false, fmt.Sprintf("has filesystem (%s)", disk.FSType)
	}

	// Check if disk has partitions or children
	if len(children) > 0 {
		// Check if any child is mounted
		for _, child := range children {
			if child.Mountpoint != "" {
				return false, fmt.Sprintf("partition mounted at %s", child.Mountpoint)
			}
		}
		return false, "has partitions"
	}

	// Check if disk is system disk (has /, /boot, etc.)
	if s.isSystemDisk(disk.Path) {
		return false, "system disk"
	}

	// Check if already in LVM
	if s.isInLVM(disk.Path) {
		return false, "already in LVM"
	}

	return true, ""
}

// GetDiskInfo returns disk info for a specific device path (used when user specifies devices)
// This skips availability check - user specified devices are trusted
func (s *Scanner) GetDiskInfo(devicePath string) (*DiskInfo, error) {
	// Get disk info using lsblk
	stdout, stderr, err := s.conn.RunCommand(fmt.Sprintf("lsblk -J -b -o NAME,SIZE,TYPE,MOUNTPOINT,FSTYPE %s", devicePath))
	if err != nil {
		return nil, fmt.Errorf("device %s not found: %s", devicePath, stderr)
	}

	var result struct {
		BlockDevices []struct {
			Name       string         `json:"name"`
			Size       FlexibleUint64 `json:"size"`
			Type       string         `json:"type"`
			Mountpoint string         `json:"mountpoint"`
			FSType     string         `json:"fstype"`
		} `json:"blockdevices"`
	}

	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		return nil, fmt.Errorf("failed to parse device info: %w", err)
	}

	if len(result.BlockDevices) == 0 {
		return nil, fmt.Errorf("device %s not found", devicePath)
	}

	bd := result.BlockDevices[0]
	disk := &DiskInfo{
		Name:        bd.Name,
		Path:        devicePath,
		Size:        uint64(bd.Size),
		SizeHuman:   formatSize(uint64(bd.Size)),
		Type:        bd.Type,
		Mountpoint:  bd.Mountpoint,
		FSType:      bd.FSType,
		IsAvailable: true, // User specified, trust it
		Reason:      "",
	}

	return disk, nil
}

// isSystemDisk checks if the disk is a system disk
func (s *Scanner) isSystemDisk(diskPath string) bool {
	// Check if disk contains root or boot partition
	stdout, _, err := s.conn.RunCommand(fmt.Sprintf("lsblk -no MOUNTPOINT %s 2>/dev/null | grep -E '^/$|^/boot'", diskPath))
	if err == nil && stdout != "" {
		return true
	}
	return false
}

// isInLVM checks if disk is already in LVM
func (s *Scanner) isInLVM(diskPath string) bool {
	stdout, _, err := s.conn.RunCommand(fmt.Sprintf("pvs --noheadings %s 2>/dev/null", diskPath))
	if err == nil && stdout != "" {
		return true
	}
	return false
}

// GetTotalCapacity calculates total capacity of available disks
func (s *Scanner) GetTotalCapacity(disks []*DiskInfo) uint64 {
	var total uint64
	for _, disk := range disks {
		if disk.IsAvailable {
			total += disk.Size
		}
	}
	return total
}

// FilterAvailableDisks filters only available disks
func FilterAvailableDisks(disks []*DiskInfo) []*DiskInfo {
	var available []*DiskInfo
	for _, disk := range disks {
		if disk.IsAvailable {
			available = append(available, disk)
		}
	}
	return available
}

// PrintDiskInfo prints disk information in a formatted way
func PrintDiskInfo(disks []*DiskInfo) {
	PrintDiskInfoWithHost(disks, "")
}

// PrintDiskInfoWithHost prints disk information with host name prefix
func PrintDiskInfoWithHost(disks []*DiskInfo, hostName string) {
	hostPrefix := ""
	if hostName != "" {
		hostPrefix = fmt.Sprintf("[%s] ", hostName)
	}

	logger.Log.Infof("%s=== Disk Scan Results ===", hostPrefix)

	available := FilterAvailableDisks(disks)

	if len(available) == 0 {
		logger.Log.Warnf("%sNo available disks found for LVM configuration", hostPrefix)
		logger.Log.Infof("%sAll disks:", hostPrefix)
		for _, disk := range disks {
			logger.Log.Infof("%s  %s (%s) - ✗ Not Available: %s",
				hostPrefix, disk.Path, disk.SizeHuman, disk.Reason)
		}
		return
	}

	logger.Log.Infof("%sFound %d available disk(s):", hostPrefix, len(available))
	for _, disk := range available {
		logger.Log.Infof("%s  ✓ %s (%s)", hostPrefix, disk.Path, disk.SizeHuman)
	}

	scanner := &Scanner{}
	totalCapacity := scanner.GetTotalCapacity(disks)
	logger.Log.Infof("%sTotal capacity: %s", hostPrefix, formatSize(totalCapacity))

	if len(disks) > len(available) {
		logger.Log.Infof("%sUnavailable disks:", hostPrefix)
		for _, disk := range disks {
			if !disk.IsAvailable {
				logger.Log.Infof("%s  ✗ %s (%s) - %s",
					hostPrefix, disk.Path, disk.SizeHuman, disk.Reason)
			}
		}
	}

	logger.Log.Infof("%s=========================", hostPrefix)
}

// formatSize formats size in bytes to human readable format
func formatSize(bytes uint64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := uint64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	units := []string{"KB", "MB", "GB", "TB", "PB"}
	return fmt.Sprintf("%.1f%s", float64(bytes)/float64(div), units[exp])
}

// ParseSize parses human readable size string to bytes
func ParseSize(sizeStr string) (uint64, error) {
	sizeStr = strings.ToUpper(strings.TrimSpace(sizeStr))

	// Extract number and unit
	var num float64
	var unit string

	if _, err := fmt.Sscanf(sizeStr, "%f%s", &num, &unit); err != nil {
		return 0, fmt.Errorf("invalid size format: %s", sizeStr)
	}

	// Convert to bytes
	multipliers := map[string]uint64{
		"B":  1,
		"K":  1024,
		"KB": 1024,
		"M":  1024 * 1024,
		"MB": 1024 * 1024,
		"G":  1024 * 1024 * 1024,
		"GB": 1024 * 1024 * 1024,
		"T":  1024 * 1024 * 1024 * 1024,
		"TB": 1024 * 1024 * 1024 * 1024,
	}

	multiplier, ok := multipliers[unit]
	if !ok {
		return 0, fmt.Errorf("unknown size unit: %s", unit)
	}

	return uint64(num * float64(multiplier)), nil
}
