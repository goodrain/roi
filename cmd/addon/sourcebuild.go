package addon

import (
	"fmt"
	"os"
	"runtime"

	"github.com/rainbond/rainbond-offline-installer/internal/sourcebuild"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/spf13/cobra"
)

// NewSourceBuildCmd creates the 'roi addon sourcebuild' command
func NewSourceBuildCmd() *cobra.Command {
	var (
		configPath   string
		arch         string
		skipDownload bool
		packagePath  string
	)

	cmd := &cobra.Command{
		Use:   "sourcebuild",
		Short: "Setup offline source code build service",
		Long: `Setup the offline source code build service for Rainbond.

This command installs all components needed for source code building in offline environments:
  - Downloads sourcebuild image package (if not exists)
  - Distributes images to chaos (builder) nodes
  - Loads images into containerd
  - Pushes images to goodrain.me registry
  - Deploys rbd-resource-proxy service
  - Configures APISIX routes

Prerequisites:
  - Rainbond cluster must be installed and running
  - Chaos nodes must be defined in cluster configuration

Examples:
  # Setup source build with auto-detected architecture
  roi addon sourcebuild

  # Setup source build for specific architecture
  roi addon sourcebuild --arch arm64

  # Skip download if package already exists
  roi addon sourcebuild --skip-download

  # Use custom package path
  roi addon sourcebuild --package-path /path/to/rainbond-sourcebuild-amd64.tar.zst`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSourceBuild(configPath, arch, skipDownload, packagePath)
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "f", "./cluster.yaml", "Path to cluster configuration file")
	cmd.Flags().StringVar(&arch, "arch", "", "Architecture (amd64 or arm64, default: auto-detect)")
	cmd.Flags().BoolVar(&skipDownload, "skip-download", false, "Skip downloading package if not exists")
	cmd.Flags().StringVar(&packagePath, "package-path", "", "Custom path to sourcebuild package")

	return cmd
}

func runSourceBuild(configPath, arch string, skipDownload bool, packagePath string) error {
	// Auto-detect architecture if not specified
	if arch == "" {
		arch = detectArch()
	}

	// Validate architecture
	if arch != "amd64" && arch != "arm64" {
		return fmt.Errorf("unsupported architecture: %s (must be amd64 or arm64)", arch)
	}

	// Warn about arm64 limitations
	if arch == "arm64" {
		logger.Log.Warn("Note: rbd-resource-proxy currently only provides amd64 images.")
		logger.Log.Warn("arm64 support may have limited functionality.")
		fmt.Println()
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
		SkipDownload:   skipDownload,
		PackagePath:    packagePath,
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

// detectArch detects the current system architecture
func detectArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "amd64"
	case "arm64":
		return "arm64"
	default:
		logger.Log.Warnf("Unknown architecture %s, defaulting to amd64", runtime.GOARCH)
		return "amd64"
	}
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
