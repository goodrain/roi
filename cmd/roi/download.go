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
		outputDir    string
		components   []string
		concurrent   int
		dryRun       bool
		autoConfirm  bool
		rke2Version  string
		rbdVersion   string
		arch         string
	)

	cmd := &cobra.Command{
		Use:   "download",
		Short: "Download all offline packages required for installation",
		Long: `Download all offline packages required for cluster installation.

This command downloads all necessary packages to a local directory.
These packages can then be used for offline installation without internet connectivity.

Packages include:
  - RKE2 binaries and images
  - Storage provisioners (NFS, LVM)
  - Rainbond components

The downloaded packages are cached locally and can be reused across
multiple cluster installations.

Examples:
  # Download all packages with default versions
  roi download

  # Download to a custom directory
  roi download --output-dir /data/offline-packages

  # Download specific components only
  roi download --components rke2,storage

  # Download with specific versions
  roi download --rke2-version v1.28.15+rke2r1 --rbd-version v6.4.0-release

  # Download for specific architecture (default: auto-detect current machine)
  roi download --arch amd64

  # Preview what would be downloaded (dry run)
  roi download --dry-run

  # Auto-confirm without prompting
  roi download -y`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDownload(outputDir, components, concurrent, dryRun, autoConfirm, rke2Version, rbdVersion, arch)
		},
	}

	cmd.Flags().StringVarP(&outputDir, "output-dir", "o", "./offline-packages", "Output directory for downloaded packages")
	cmd.Flags().StringSliceVar(&components, "components", nil, "Download specific components only (comma-separated: rke2,storage,rainbond)")
	cmd.Flags().IntVar(&concurrent, "concurrent", 3, "Number of concurrent downloads")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show what would be downloaded without actually downloading")
	cmd.Flags().BoolVarP(&autoConfirm, "yes", "y", false, "Auto-confirm download without prompting")
	cmd.Flags().StringVar(&rke2Version, "rke2-version", "", "RKE2 version to download (default: from cluster defaults)")
	cmd.Flags().StringVar(&rbdVersion, "rbd-version", "", "Rainbond version to download (default: from cluster defaults)")
	cmd.Flags().StringVar(&arch, "arch", "", "Architecture (amd64 or arm64, default: auto-detect)")

	return cmd
}

func runDownload(outputDir string, components []string, concurrent int, dryRun, autoConfirm bool, rke2Version, rbdVersion, arch string) error {
	logger.Log.Info("🚀 Rainbond Offline Package Downloader")
	logger.Log.Info("=" + strings.Repeat("=", 50))
	fmt.Println()

	// 1. Create a minimal cluster configuration with defaults
	logger.Log.Info("Preparing download configuration...")
	cluster := &v1alpha1.Cluster{}
	cluster.ApplyDefaults()

	// Override versions if specified
	if rke2Version != "" {
		cluster.Kubernetes.Version = rke2Version
	}
	if rbdVersion != "" {
		cluster.Rainbond.Version = rbdVersion
	}

	// Enable all storage options by default (download all packages)
	cluster.Storage.NFS.Enabled = true
	cluster.Storage.NFS.StorageClass.Enabled = true
	cluster.Storage.LVM.Enabled = true

	// Enable MySQL by default (download MySQL chart)
	cluster.Database.MySQL.Enabled = true

	logger.Log.Infof("RKE2 Version: %s", cluster.Kubernetes.Version)
	logger.Log.Infof("Rainbond Version: %s", cluster.Rainbond.Version)
	if arch != "" {
		logger.Log.Infof("Architecture: %s (specified)", arch)
	}
	fmt.Println()

	// 2. Analyze configuration and generate package manifest
	analyzer := packages.NewAnalyzer(cluster)
	if arch != "" {
		analyzer.SetArch(arch)
	}

	var manifest *packages.PackageManifest
	var err error
	if len(components) > 0 {
		logger.Log.Infof("Downloading specific components: %v", components)
		manifest, err = analyzer.AnalyzeComponents(components)
	} else {
		logger.Log.Info("Downloading all components...")
		manifest, err = analyzer.Analyze()
	}

	if err != nil {
		return fmt.Errorf("failed to analyze packages: %w", err)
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
	logger.Log.Info("  2. Create your cluster configuration:")
	logger.Log.Info("     roi init")
	logger.Log.Info("")
	logger.Log.Info("  3. Install cluster (will use local packages automatically):")
	logger.Log.Info("     roi up -c cluster.yaml")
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
