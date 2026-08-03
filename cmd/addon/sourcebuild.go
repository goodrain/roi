package addon

import (
	"fmt"
	"os"

	"github.com/rainbond/rainbond-offline-installer/internal/sourcebuild"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/spf13/cobra"
)

// NewSourceBuildCmd creates the 'roi addon sourcebuild' command
func NewSourceBuildCmd() *cobra.Command {
	var (
		configPath string
		arch       string
		multiArch  bool
	)

	cmd := &cobra.Command{
		Use:   "sourcebuild",
		Short: "Setup offline CNB source build assets",
		Long: `Setup the offline CNB source build assets for Rainbond.

This command installs the CNB resources needed for source code building in offline environments:
  - Sets up CNB offline packages
  - Distributes CNB images to chaos nodes
  - Loads CNB images into containerd
  - Publishes CNB images for Rainbond builds

Prerequisites:
  - Rainbond cluster must be installed and running
  - Chaos nodes must be defined in cluster configuration
  - Offline packages must be downloaded first (roi download)

Examples:
  # Setup CNB source build with auto-detected architecture
  roi addon sourcebuild

  # Setup CNB source build for specific architecture
  roi addon sourcebuild --arch arm64

  # Setup CNB assets on heterogeneous chaos nodes
  roi addon sourcebuild --multiarch`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSourceBuild(configPath, arch, multiArch)
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "f", "./cluster.yaml", "Path to cluster configuration file")
	cmd.Flags().StringVar(&arch, "arch", "", "Architecture (amd64 or arm64, default: auto-detect)")
	cmd.Flags().BoolVar(&multiArch, "multiarch", false, "Enable heterogeneous amd64 and arm64 chaos nodes")

	return cmd
}

func runSourceBuild(configPath, arch string, multiArch bool) error {
	if multiArch && arch != "" {
		return fmt.Errorf("--multiarch cannot be combined with --arch")
	}

	// Validate architecture
	if arch != "" && arch != "amd64" && arch != "arm64" {
		return fmt.Errorf("unsupported architecture: %s (must be amd64 or arm64)", arch)
	}

	// Load cluster configuration
	cluster, err := loadClusterConfig(configPath)
	if err != nil {
		return fmt.Errorf("failed to load cluster configuration: %w", err)
	}

	// Create service config
	config := &sourcebuild.Config{
		Cluster:        cluster,
		Arch:           arch,
		MultiArch:      multiArch,
		KubeconfigPath: "/etc/rancher/rke2/rke2.yaml",
	}

	// Create and run service
	service := sourcebuild.NewService(config)
	defer service.Close()

	if err := service.Setup(); err != nil {
		return err
	}

	return nil
}

// loadClusterConfig loads the cluster configuration from file
func loadClusterConfig(configPath string) (*v1alpha1.Cluster, error) {
	// Check if config file exists
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		return nil, fmt.Errorf("cluster configuration file not found: %s", configPath)
	}

	// Load configuration
	cluster, err := v1alpha1.LoadConfig(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to parse cluster configuration: %w", err)
	}

	return cluster, nil
}
