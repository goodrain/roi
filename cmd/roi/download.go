package roi

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
	"github.com/spf13/cobra"
)

// NewDownloadCommand creates the 'roi download' command
func NewDownloadCommand() *cobra.Command {
	var (
		configFile   string
		outputDir    string
		components   []string
		concurrent   int
		dryRun       bool
		autoConfirm  bool
	)

	cmd := &cobra.Command{
		Use:   "download",
		Short: "Download all offline packages required for installation",
		Long: `Download all offline packages required for cluster installation.

This command analyzes your cluster.yaml configuration and downloads all
necessary packages to a local directory. These packages can then be used
for offline installation without internet connectivity.

Packages include:
  - RKE2 binaries and images
  - Storage provisioners (NFS, LVM)
  - Rainbond components

The downloaded packages are cached locally and can be reused across
multiple cluster installations.

Examples:
  # Download all packages for your cluster
  roi download -c cluster.yaml

  # Download to a custom directory
  roi download -c cluster.yaml --output-dir /data/offline-packages

  # Download specific components only
  roi download -c cluster.yaml --components rke2,storage

  # Preview what would be downloaded (dry run)
  roi download -c cluster.yaml --dry-run

  # Auto-confirm without prompting
  roi download -c cluster.yaml -y`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDownload(configFile, outputDir, components, concurrent, dryRun, autoConfirm)
		},
	}

	cmd.Flags().StringVarP(&configFile, "config", "c", "cluster.yaml", "Cluster configuration file")
	cmd.Flags().StringVarP(&outputDir, "output-dir", "o", "./offline-packages", "Output directory for downloaded packages")
	cmd.Flags().StringSliceVar(&components, "components", nil, "Download specific components only (comma-separated: rke2,storage,rainbond)")
	cmd.Flags().IntVar(&concurrent, "concurrent", 3, "Number of concurrent downloads")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show what would be downloaded without actually downloading")
	cmd.Flags().BoolVarP(&autoConfirm, "yes", "y", false, "Auto-confirm download without prompting")

	return cmd
}

func runDownload(configFile, outputDir string, components []string, concurrent int, dryRun, autoConfirm bool) error {
	logger.Log.Info("🚀 Rainbond Offline Package Downloader")
	logger.Log.Info("=" + strings.Repeat("=", 50))
	fmt.Println()

	// 1. Load configuration
	logger.Log.Infof("Loading configuration from: %s", configFile)
	cluster, err := v1alpha1.LoadConfig(configFile)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	// Apply defaults
	cluster.ApplyDefaults()
	cluster.AutoInfer()

	// 2. Analyze configuration and generate package manifest
	logger.Log.Info("Analyzing cluster configuration...")
	analyzer := packages.NewAnalyzer(cluster)

	var manifest *packages.PackageManifest
	if len(components) > 0 {
		logger.Log.Infof("Downloading specific components: %v", components)
		manifest, err = analyzer.AnalyzeComponents(components)
	} else {
		manifest, err = analyzer.Analyze()
	}

	if err != nil {
		return fmt.Errorf("failed to analyze configuration: %w", err)
	}

	if len(manifest.Packages) == 0 {
		logger.Log.Warn("No packages to download")
		return nil
	}

	// 3. Display package list
	fmt.Println()
	logger.Log.Info("📦 Packages to download:")
	logger.Log.Info("─" + strings.Repeat("─", 80))
	fmt.Printf("%-15s %-45s %10s\n", "Component", "Package", "Size")
	logger.Log.Info("─" + strings.Repeat("─", 80))

	totalSize := int64(0)
	for _, pkg := range manifest.Packages {
		sizeStr := humanizeBytes(pkg.Size)
		status := ""
		if pkg.Exists() {
			status = " ✓ (cached)"
			sizeStr = "skip"
		} else {
			totalSize += pkg.Size
		}

		fmt.Printf("%-15s %-45s %10s%s\n", pkg.Component, pkg.Name, sizeStr, status)
	}

	logger.Log.Info("─" + strings.Repeat("─", 80))
	fmt.Printf("Total download size: %s\n", humanizeBytes(totalSize))
	fmt.Printf("Output directory: %s\n", outputDir)
	fmt.Println()

	// Dry run mode - just show what would be downloaded
	if dryRun {
		logger.Log.Info("✓ Dry run complete (no packages downloaded)")
		return nil
	}

	// 4. Confirm download
	if !autoConfirm {
		fmt.Print("Start download? [y/N]: ")
		var response string
		fmt.Scanln(&response)
		response = strings.ToLower(strings.TrimSpace(response))
		if response != "y" && response != "yes" {
			logger.Log.Info("Download cancelled")
			return nil
		}
	}

	// 5. Download packages
	fmt.Println()
	logger.Log.Info("⬇️  Downloading packages...")
	logger.Log.Info("─" + strings.Repeat("─", 50))

	downloader := packages.NewDownloader(outputDir)
	downloader.SetConcurrent(concurrent)

	if err := downloader.DownloadAll(manifest); err != nil {
		return fmt.Errorf("download failed: %w", err)
	}

	// 6. Save manifest
	manifestPath := fmt.Sprintf("%s/manifest.yaml", outputDir)
	if err := manifest.Save(manifestPath); err != nil {
		logger.Log.Warnf("Failed to save manifest: %v", err)
	} else {
		logger.Log.Infof("✓ Manifest saved to: %s", manifestPath)
	}

	// 7. Success summary
	fmt.Println()
	logger.Log.Info("=" + strings.Repeat("=", 50))
	logger.Log.Info("✅ All packages downloaded successfully!")
	logger.Log.Info("=" + strings.Repeat("=", 50))
	fmt.Println()
	logger.Log.Infof("📂 Packages location: %s", outputDir)
	logger.Log.Info("")
	logger.Log.Info("Next steps:")
	logger.Log.Info("  1. (Optional) Package for offline transfer:")
	logger.Log.Infof("     tar -czf offline-packages.tar.gz %s", outputDir)
	logger.Log.Info("")
	logger.Log.Info("  2. Install cluster (will use local packages automatically):")
	logger.Log.Infof("     roi up -c %s", configFile)
	fmt.Println()

	return nil
}

// humanizeBytes converts bytes to human-readable format
func humanizeBytes(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}

	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}

	units := []string{"KB", "MB", "GB", "TB"}
	return fmt.Sprintf("%.1f %s", float64(bytes)/float64(div), units[exp])
}
