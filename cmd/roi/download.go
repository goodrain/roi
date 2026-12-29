package roi

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
	"github.com/spf13/cobra"
)

// NewDownloadCommand creates the 'roi download' command
func NewDownloadCommand() *cobra.Command {
	var (
		outputDir   string
		components  []string
		dryRun      bool
		autoConfirm bool
		rke2Version string
		rbdVersion  string
		arch        string
		details     bool
		legacyCNB   bool
	)

	cmd := &cobra.Command{
		Use:   "download",
		Short: "Download all offline packages required for installation",
		Long: `Download all offline packages required for cluster installation.

This command downloads all necessary packages to a local directory.
These packages can then be used for offline installation without internet connectivity.

Packages include:
  - RKE2 binaries and images
  - Storage provisioners (NFS)
  - Rainbond components

The downloaded packages are cached locally and can be reused across
multiple cluster installations.

Examples:
  # Download all packages with default versions
  roi download

  # Download with specific versions
  roi download --rbd-version v6.4.1-release

  # Download for a specific architecture (default: auto-detect current machine)
  roi download --arch amd64

  # Download artifacts for heterogeneous amd64 and arm64 nodes
  roi download --arch all

  # Show download URLs
  roi download --details`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDownload(outputDir, components, dryRun, autoConfirm, rke2Version, rbdVersion, arch, details, false, legacyCNB)
		},
	}

	cmd.Flags().StringVarP(&outputDir, "output-dir", "o", "./offline-packages", "Output directory for downloaded packages")
	cmd.Flags().StringSliceVar(&components, "components", nil, "Download specific components only (comma-separated: rke2,storage,rainbond)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show what would be downloaded without actually downloading")
	cmd.Flags().BoolVarP(&autoConfirm, "yes", "y", false, "Auto-confirm download without prompting")
	cmd.Flags().StringVar(&rke2Version, "rke2-version", "", "RKE2 version to download (default: from cluster defaults)")
	cmd.Flags().StringVar(&rbdVersion, "rbd-version", "", "Rainbond version to download (default: from cluster defaults)")
	cmd.Flags().StringVar(&arch, "arch", "", "Architecture (amd64, arm64, or all; default: auto-detect)")
	cmd.Flags().BoolVar(&details, "details", false, "Show download URLs for each package")
	cmd.Flags().BoolVar(&legacyCNB, "legacy-cnb", false, "Explicitly use historical mutable CNB packages for old releases without a CNB manifest (no snapshot consistency guarantee)")

	cmd.Flags().MarkHidden("dry-run")
	cmd.Flags().MarkHidden("rke2-version")
	cmd.Flags().MarkHidden("yes")
	cmd.Flags().MarkHidden("output-dir")
	cmd.Flags().MarkHidden("components")

	return cmd
}

func runDownload(outputDir string, components []string, dryRun, autoConfirm bool, rke2Version, rbdVersion, arch string, details bool, excludeSourceBuild bool, legacyCNB bool) error {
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

	// Enable storage options by default (download all packages)
	cluster.Storage.NFS.Enabled = true
	cluster.Storage.NFS.StorageClass.Enabled = true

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
	analyzer.SetExcludeSourceBuild(excludeSourceBuild)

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

	cnbRelease, err := resolveDownloadCNB(manifest, cluster.Rainbond.Version, arch, outputDir, legacyCNB, packages.FetchCNBRelease)
	if err != nil {
		return err
	}

	// 3. Fetch real package sizes from remote servers
	downloader := packages.NewDownloader(outputDir)
	fmt.Print("Fetching package sizes...")
	downloader.FetchPackageSizes(manifest.Packages)
	fmt.Print("\r" + strings.Repeat(" ", 30) + "\r") // Clear the line

	// 4. Display package list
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

		// Show download URLs if details flag is set
		if details && len(pkg.URLs) > 0 {
			for i, url := range pkg.URLs {
				if i == 0 {
					fmt.Printf("  └─ URL: %s\n", url)
				} else {
					fmt.Printf("  └─ Mirror: %s\n", url)
				}
			}
		}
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

	downloader = packages.NewDownloader(outputDir)
	if err := downloader.DownloadAll(manifest); err != nil {
		return fmt.Errorf("download failed: %w", err)
	}

	if cnbRelease != nil {
		if !cnbRelease.HasImagesArchive() {
			for _, pkg := range manifest.Packages {
				if pkg.Component == "sourcebuild" && pkg.SHA256 != "" && strings.HasSuffix(pkg.LocalPath, ".tar.gz") {
					sidecarPath := filepath.Join(outputDir, pkg.LocalPath+".sha256")
					sidecarData := []byte(pkg.SHA256 + "  " + pkg.LocalPath + "\n")
					if err := os.WriteFile(sidecarPath, sidecarData, 0644); err != nil {
						return fmt.Errorf("write CNB package checksum %s: %w", sidecarPath, err)
					}
				}
			}
			if _, err := cnbRelease.ResolveLocalPackage(outputDir, "images", "all"); err != nil {
				return fmt.Errorf("CNB release %s uses direct OCI images without a pre-built images archive; run scripts/download-cnb-release.py --release %s --output-dir %s to pack cnb-images-all.tar.gz: %w", cnbRelease.Release, cluster.Rainbond.Version, outputDir, err)
			}
		}
		if err := cnbRelease.Save(outputDir); err != nil {
			return fmt.Errorf("save fixed CNB release: %w", err)
		}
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
	logger.Log.Infof("📂 Packages location: %s", outputDir)
	fmt.Println()

	return nil
}

// resolveDownloadCNB is kept separate so fail-closed behavior can be verified
// without a network server or downloading multi-gigabyte image packages.
func resolveDownloadCNB(manifest *packages.PackageManifest, release, arch, outputDir string, legacy bool, fetch func(string) (*packages.CNBRelease, error)) (*packages.CNBRelease, error) {
	for _, pkg := range manifest.Packages {
		if pkg.Component != "sourcebuild" {
			continue
		}
		if legacy {
			if _, err := os.Lstat(filepath.Join(outputDir, "cnb-release.json")); err == nil || !os.IsNotExist(err) {
				return nil, fmt.Errorf("cannot mix legacy CNB assets with a fixed release directory")
			}
			logger.Log.Warn("Legacy CNB mode: historical URLs are mutable and do not guarantee consistency with the selected platform release")
			return nil, nil
		}
		cnbRelease, err := fetch(release)
		if err != nil {
			return nil, fmt.Errorf("resolve fixed CNB release (no legacy fallback): %w", err)
		}
		if err := cnbRelease.CheckDestination(outputDir); err != nil {
			return nil, err
		}
		selectedArch := arch
		if selectedArch == "" {
			selectedArch = runtime.GOARCH
		}
		fixed, err := cnbRelease.DownloadPackages(selectedArch)
		if cnbRelease.IsOnlineDelivery() && (err != nil || !cnbRelease.HasImagesArchive()) {
			if prebuilt, prebuiltErr := cnbRelease.FetchPrebuiltPackages(release, selectedArch); prebuiltErr == nil {
				fixed = prebuilt
				err = nil
			}
		}
		if err != nil {
			return nil, err
		}
		filtered := make([]packages.Package, 0, len(manifest.Packages))
		for _, existing := range manifest.Packages {
			if existing.Component != "sourcebuild" {
				filtered = append(filtered, existing)
			}
		}
		manifest.Packages = append(filtered, fixed...)
		return cnbRelease, nil
	}
	return nil, nil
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
