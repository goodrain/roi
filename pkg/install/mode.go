package install

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
)

// DetermineMode automatically determines installation mode based on cluster configuration
func DetermineMode(cluster *v1alpha1.Cluster) InstallMode {
	// Single node mode: only one host
	if cluster.IsSingleNodeMode() {
		return ModeSingleNode
	}

	// Production mode: multi-node with external components
	if cluster.IsProductionMode() {
		return ModeProduction
	}

	// Multi-node but not full production (e.g., 3-node without Harbor/MySQL)
	// Treat as production mode
	return ModeProduction
}

// ValidateMode validates if the mode is compatible with cluster configuration
func ValidateMode(mode InstallMode, cluster *v1alpha1.Cluster) error {
	switch mode {
	case ModeSingleNode:
		// Single node mode requires exactly one host
		if !cluster.IsSingleNodeMode() {
			return fmt.Errorf("single-node mode requires exactly 1 host, got %d", len(cluster.Hosts))
		}

		// Single node mode should not have external components enabled
		// However, NFS is allowed (NFS server and client on same node)
		if cluster.Database.MySQL.Enabled {
			return fmt.Errorf("single-node mode does not support external MySQL (use built-in database)")
		}
		if cluster.Registry.Harbor.Enabled {
			return fmt.Errorf("single-node mode does not support external Harbor (use built-in registry)")
		}

	case ModeProduction:
		// Production mode requires multiple nodes
		if cluster.IsSingleNodeMode() {
			return fmt.Errorf("production mode requires multiple hosts, got only 1")
		}

	case ModeAuto:
		// Auto mode is always valid (will be resolved later)
		return nil

	default:
		return fmt.Errorf("invalid installation mode: %s", mode)
	}

	return nil
}

// GetModeDescription returns a human-readable description of the mode
func GetModeDescription(mode InstallMode) string {
	switch mode {
	case ModeSingleNode:
		return "Single Node (All-in-One): Rainbond with built-in registry and database (NFS optional)"
	case ModeProduction:
		return "Production (Multi-Node): Full cluster with external Harbor, MySQL, and NFS"
	case ModeAuto:
		return "Auto: Automatically determine mode based on configuration"
	default:
		return "Unknown mode"
	}
}

// GetRequiredPhases returns the required phases for a specific mode
func GetRequiredPhases(mode InstallMode, cluster *v1alpha1.Cluster) []string {
	switch mode {
	case ModeSingleNode:
		// Single node: minimal phases
		phases := []string{"check"}

		// Add LVM if configured
		if cluster.Storage.LVM.Enabled {
			phases = append(phases, "lvm")
		}

		phases = append(phases, "optimize", "rke2")

		// Add NFS if enabled (NFS server and client on same node)
		if cluster.Storage.NFS.Enabled {
			phases = append(phases, "nfs")
		}

		phases = append(phases, "rainbond")

		return phases

	case ModeProduction:
		// Production: all phases
		phases := []string{"check"}

		// Add LVM if configured
		if cluster.Storage.LVM.Enabled {
			phases = append(phases, "lvm")
		}

		phases = append(phases, "optimize", "rke2")

		// Add NFS if enabled
		if cluster.Storage.NFS.Enabled {
			phases = append(phases, "nfs")
		}

		// Add MySQL if enabled
		if cluster.Database.MySQL.Enabled {
			phases = append(phases, "mysql")
		}

		// Add Harbor if enabled
		if cluster.Registry.Harbor.Enabled {
			phases = append(phases, "harbor")
		}

		phases = append(phases, "rainbond")

		return phases

	default:
		return []string{}
	}
}

// insertAfter inserts a value after a specific element in a slice
func insertAfter(slice []string, after, value string) []string {
	for i, v := range slice {
		if v == after {
			result := make([]string, 0, len(slice)+1)
			result = append(result, slice[:i+1]...)
			result = append(result, value)
			result = append(result, slice[i+1:]...)
			return result
		}
	}
	// If 'after' not found, append at the end
	return append(slice, value)
}
