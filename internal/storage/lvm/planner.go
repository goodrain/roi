package lvm

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
)

// LVMPlan represents an LVM configuration plan
type LVMPlan struct {
	Devices      []string           // Physical devices to use
	VGName       string             // Volume group name
	LVs          []LVPlan           // Logical volume plans
	TotalSize    uint64             // Total size in bytes
	TotalSizeStr string             // Human readable total size
}

// LVPlan represents a logical volume plan
type LVPlan struct {
	Name         string // LV name
	Size         uint64 // Size in bytes
	SizeStr      string // Human readable size
	MountPath    string // Mount path
	FSType       string // Filesystem type
}

// Planner creates LVM configuration plans
type Planner struct {
	config *v1alpha1.LVMConfig
}

// NewPlanner creates a new LVM planner
func NewPlanner(config *v1alpha1.LVMConfig) *Planner {
	return &Planner{config: config}
}

// AutoPlan generates an automatic LVM configuration plan
func (p *Planner) AutoPlan(availableDisks []*DiskInfo) (*LVMPlan, error) {
	logger.Log.Info("Creating LVM configuration plan...")

	if len(availableDisks) == 0 {
		return nil, fmt.Errorf("no available disks for LVM configuration")
	}

	// Calculate total capacity
	totalCapacity := uint64(0)
	devices := make([]string, 0)
	for _, disk := range availableDisks {
		totalCapacity += disk.Size
		devices = append(devices, disk.Path)
	}

	logger.Log.Infof("Total available capacity: %s", formatSize(totalCapacity))

	// Validate minimum capacity (100GB)
	const minCapacity = 100 * 1024 * 1024 * 1024
	if totalCapacity < minCapacity {
		return nil, fmt.Errorf("total capacity %s is less than minimum required 100GB",
			formatSize(totalCapacity))
	}

	// Calculate LV sizes
	rke2Size, rainbondSize, err := p.calculateSizes(totalCapacity)
	if err != nil {
		return nil, err
	}

	// Create plan with only non-zero LVs
	plan := &LVMPlan{
		Devices:      devices,
		VGName:       "vg-rainbond",
		TotalSize:    totalCapacity,
		TotalSizeStr: formatSize(totalCapacity),
		LVs:          []LVPlan{},
	}

	// Add RKE2 LV if size > 0
	if rke2Size > 0 {
		plan.LVs = append(plan.LVs, LVPlan{
			Name:      "lv-rke2",
			Size:      rke2Size,
			SizeStr:   formatSize(rke2Size),
			MountPath: "/var/lib/rancher/rke2",
			FSType:    "xfs",
		})
	} else {
		logger.Log.Info("Skipping lv-rke2 (rke2Percentage is 0)")
	}

	// Add Rainbond LV if size > 0
	if rainbondSize > 0 {
		plan.LVs = append(plan.LVs, LVPlan{
			Name:      "lv-rainbond",
			Size:      rainbondSize,
			SizeStr:   formatSize(rainbondSize),
			MountPath: "/opt/rainbond",
			FSType:    "xfs",
		})
	} else {
		logger.Log.Info("Skipping lv-rainbond (rainbondPercentage is 0)")
	}

	// Validate at least one LV is created
	if len(plan.LVs) == 0 {
		return nil, fmt.Errorf("no logical volumes to create (both percentages are 0)")
	}

	return plan, nil
}

// calculateSizes calculates LV sizes based on configuration
func (p *Planner) calculateSizes(totalCapacity uint64) (rke2Size, rainbondSize uint64, err error) {
	// Check if fixed sizes are specified
	if p.config.RKE2Size != "" && p.config.RainbondSize != "" {
		// Use fixed sizes
		rke2Size, err = ParseSize(p.config.RKE2Size)
		if err != nil {
			return 0, 0, fmt.Errorf("invalid RKE2 size: %w", err)
		}

		rainbondSize, err = ParseSize(p.config.RainbondSize)
		if err != nil {
			return 0, 0, fmt.Errorf("invalid Rainbond size: %w", err)
		}

		// Align sizes to 512-byte boundary (required by LVM)
		rke2Size = alignToSector(rke2Size)
		rainbondSize = alignToSector(rainbondSize)

		// Validate total
		if rke2Size+rainbondSize > totalCapacity {
			return 0, 0, fmt.Errorf("specified sizes (%s + %s) exceed total capacity %s",
				formatSize(rke2Size), formatSize(rainbondSize), formatSize(totalCapacity))
		}

		logger.Log.Infof("Using fixed sizes: RKE2=%s, Rainbond=%s",
			formatSize(rke2Size), formatSize(rainbondSize))
		return rke2Size, rainbondSize, nil
	}

	// Use percentage-based allocation
	rke2Percentage := p.config.RKE2Percentage
	rainbondPercentage := p.config.RainbondPercentage

	// Apply defaults if not specified
	if rke2Percentage == 0 && rainbondPercentage == 0 {
		rke2Percentage = 70
		rainbondPercentage = 30
	}

	// Validate percentages
	if rke2Percentage+rainbondPercentage != 100 {
		return 0, 0, fmt.Errorf("percentages must sum to 100 (got %d + %d = %d)",
			rke2Percentage, rainbondPercentage, rke2Percentage+rainbondPercentage)
	}

	// Calculate sizes (reserve 1% for LVM metadata)
	usableCapacity := totalCapacity * 99 / 100
	rke2Size = usableCapacity * uint64(rke2Percentage) / 100
	rainbondSize = usableCapacity * uint64(rainbondPercentage) / 100

	// Align sizes to 512-byte boundary (required by LVM)
	rke2Size = alignToSector(rke2Size)
	rainbondSize = alignToSector(rainbondSize)

	logger.Log.Infof("Using percentage allocation: RKE2=%d%% (%s), Rainbond=%d%% (%s)",
		rke2Percentage, formatSize(rke2Size),
		rainbondPercentage, formatSize(rainbondSize))

	return rke2Size, rainbondSize, nil
}

// ValidatePlan validates an LVM plan
func (p *Planner) ValidatePlan(plan *LVMPlan) error {
	if len(plan.Devices) == 0 {
		return fmt.Errorf("no devices in plan")
	}

	if plan.VGName == "" {
		return fmt.Errorf("volume group name is empty")
	}

	if len(plan.LVs) == 0 {
		return fmt.Errorf("no logical volumes in plan")
	}

	// Validate each LV
	totalLVSize := uint64(0)
	for _, lv := range plan.LVs {
		if lv.Name == "" {
			return fmt.Errorf("logical volume name is empty")
		}
		if lv.Size == 0 {
			return fmt.Errorf("logical volume %s has zero size", lv.Name)
		}
		if lv.MountPath == "" {
			return fmt.Errorf("logical volume %s has no mount path", lv.Name)
		}
		totalLVSize += lv.Size
	}

	// Validate total size (allow 2% overhead for LVM metadata)
	if totalLVSize > plan.TotalSize*102/100 {
		return fmt.Errorf("total LV size %s exceeds capacity %s",
			formatSize(totalLVSize), formatSize(plan.TotalSize))
	}

	return nil
}

// PrintPlan prints the LVM plan in a formatted way
func PrintPlan(plan *LVMPlan) {
	PrintPlanWithHost(plan, "")
}

// PrintPlanWithHost prints plan with host name prefix
func PrintPlanWithHost(plan *LVMPlan, hostName string) {
	hostPrefix := ""
	if hostName != "" {
		hostPrefix = fmt.Sprintf("[%s] ", hostName)
	}

	logger.Log.Infof("%s=== LVM Configuration Plan ===", hostPrefix)
	logger.Log.Infof("%sVolume Group: %s", hostPrefix, plan.VGName)
	logger.Log.Infof("%sTotal Capacity: %s", hostPrefix, plan.TotalSizeStr)
	logger.Log.Infof("%sPhysical Volumes:", hostPrefix)
	for _, dev := range plan.Devices {
		logger.Log.Infof("%s  - %s", hostPrefix, dev)
	}
	logger.Log.Infof("%sLogical Volumes:", hostPrefix)
	for _, lv := range plan.LVs {
		logger.Log.Infof("%s  - %-15s: %8s -> %s (filesystem: %s)",
			hostPrefix, lv.Name, lv.SizeStr, lv.MountPath, lv.FSType)
	}
	logger.Log.Infof("%s==============================", hostPrefix)
}

// PromptConfirmation prompts user to confirm the plan
func PromptConfirmation(plan *LVMPlan) (bool, error) {
	return PromptConfirmationWithHost(plan, "")
}

// PromptConfirmationWithHost prompts user to confirm the plan with host name
func PromptConfirmationWithHost(plan *LVMPlan, hostName string) (bool, error) {
	hostPrefix := ""
	if hostName != "" {
		hostPrefix = fmt.Sprintf("[%s] ", hostName)
	}

	logger.Log.Warnf("%s⚠️  WARNING: This operation will:", hostPrefix)
	logger.Log.Infof("%s   1. Use the following disks for LVM configuration:", hostPrefix)
	for _, dev := range plan.Devices {
		logger.Log.Infof("%s      - %s", hostPrefix, dev)
	}
	logger.Log.Infof("%s   2. Create volume group and logical volumes", hostPrefix)
	logger.Log.Infof("%s   3. Format and mount filesystems", hostPrefix)
	logger.Log.Warnf("%s   All data on these disks will be LOST!", hostPrefix)

	fmt.Printf("\n[%s] Do you want to continue? [y/N]: ", hostName)
	var response string
	fmt.Scanln(&response)

	if response != "y" && response != "Y" {
		return false, nil
	}

	return true, nil
}

// alignToSector aligns size to 512-byte sector boundary (required by LVM)
// Rounds down to ensure we don't exceed available space
func alignToSector(size uint64) uint64 {
	const sectorSize = 512
	return (size / sectorSize) * sectorSize
}
