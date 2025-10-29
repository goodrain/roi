package lvm

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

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
	// Note: size is uint64 because we use -b flag (bytes as number)
	var lsblkOutput struct {
		BlockDevices []struct {
			Name       string `json:"name"`
			Size       uint64 `json:"size"`
			Type       string `json:"type"`
			Mountpoint string `json:"mountpoint"`
			FSType     string `json:"fstype"`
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
			Size:       dev.Size,
			SizeHuman:  formatSize(dev.Size),
		}

		// Check if disk is available
		disk.IsAvailable, disk.Reason = s.checkDiskAvailability(disk, dev.Children)

		disks = append(disks, disk)
	}

	return disks, nil
}

// checkDiskAvailability checks if a disk is available for LVM
func (s *Scanner) checkDiskAvailability(disk *DiskInfo, children []struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Mountpoint string `json:"mountpoint"`
}) (bool, string) {
	// Minimum size check (100GB)
	const minSize = 100 * 1024 * 1024 * 1024 // 100GB in bytes
	if disk.Size < minSize {
		return false, fmt.Sprintf("too small (minimum 100GB required)")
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
	logger.Log.Info("=== Disk Scan Results ===")

	available := FilterAvailableDisks(disks)

	if len(available) == 0 {
		logger.Log.Warn("No available disks found for LVM configuration")
		logger.Log.Info("\nAll disks:")
		for _, disk := range disks {
			logger.Log.Infof("  %s (%s) - %s: %s",
				disk.Path, disk.SizeHuman, "✗ Not Available", disk.Reason)
		}
		return
	}

	logger.Log.Infof("Found %d available disk(s):", len(available))
	for _, disk := range available {
		logger.Log.Infof("  ✓ %s (%s)", disk.Path, disk.SizeHuman)
	}

	scanner := &Scanner{}
	totalCapacity := scanner.GetTotalCapacity(disks)
	logger.Log.Infof("\nTotal capacity: %s", formatSize(totalCapacity))

	if len(disks) > len(available) {
		logger.Log.Info("\nUnavailable disks:")
		for _, disk := range disks {
			if !disk.IsAvailable {
				logger.Log.Infof("  ✗ %s (%s) - %s",
					disk.Path, disk.SizeHuman, disk.Reason)
			}
		}
	}

	logger.Log.Info("=========================")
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
