package roi

import (
	"fmt"
	"net"
	"os"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/install"
	"github.com/spf13/cobra"
)

var (
	// Configuration file
	upConfig string

	// Phase execution flags
	upPhaseCheck    bool
	upPhaseOptimize bool
	upPhaseRKE2     bool
	upPhaseMySQL    bool
	// upPhaseHarbor   bool  // TODO: Harbor installation - to be implemented later
	upPhaseRainbond bool

	// Storage-specific flags (fine-grained control)
	upStorageLVM            bool
	upStorageNFS            bool
	upStorageNFSProvisioner bool

	// Installation options
	upSkipProdCheck bool
	upSkipOptimize  bool

	// Single-node mode flag
	upSingleMode bool
)

// NewUpCommand creates the 'roi up' command for cluster installation
func NewUpCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "up",
		Short: "Install Rainbond cluster",
		Long: `Install Rainbond cluster from configuration file.

Configuration File:
  A cluster.yaml configuration file is required for installation.
  Use --single flag for quick single-node installation with auto-generated config.

  Default configuration file: ./cluster.yaml

  Examples:
    roi up                    # Install using cluster.yaml (required)
    roi up -f production.yaml # Use custom config file
    roi up --single           # Single-node installation (auto-generate config)

Production Environment Checks:
  By default, production environment checks (hardware, disk I/O, network) are
  automatically run before installation to ensure the environment meets requirements.

  Examples:
    roi up                              # Run with production checks (default)
    roi up --skip-production-check      # Skip production checks (for testing)

Phase Execution:
  Execute specific installation phases independently.

  Examples:
    roi up --check            # Only run environment checks
    roi up --optimize         # Only optimize system
    roi up --rke2             # Only install RKE2
    roi up --rainbond         # Only install Rainbond

  Available phases:
    --check      : Environment validation (includes production checks)
    --optimize   : System optimization
    --rke2       : RKE2 Kubernetes installation
    --mysql      : MySQL cluster installation
    --rainbond   : Rainbond platform installation

Storage Operations:
  Execute storage-specific operations independently.

  Examples:
    roi up --storage-lvm               # Configure LVM storage
    roi up --storage-nfs               # Setup NFS server
    roi up --storage-nfs-provisioner   # Install NFS provisioner

  Available storage operations:
    --storage-lvm               : Auto-configure LVM (scan disks, create VG/LV)
    --storage-nfs               : Setup NFS server
    --storage-nfs-provisioner   : Install NFS CSI provisioner

Requirements:
  - Must run as root user
  - Any Linux distribution, minimum 4C8G`,
		RunE: runUp,
	}

	// Configuration file
	cmd.Flags().StringVarP(&upConfig, "file", "f", "cluster.yaml", "Cluster configuration file")

	// Phase execution flags
	cmd.Flags().BoolVar(&upPhaseCheck, "check", false, "Execute check phase only")
	cmd.Flags().BoolVar(&upPhaseOptimize, "optimize", false, "Execute system optimization phase only")
	cmd.Flags().BoolVar(&upPhaseRKE2, "rke2", false, "Execute RKE2 installation phase only")
	cmd.Flags().BoolVar(&upPhaseMySQL, "mysql", false, "Execute MySQL installation phase only")
	// cmd.Flags().BoolVar(&upPhaseHarbor, "harbor", false, "Execute Harbor installation phase only")  // TODO: Harbor - to be implemented
	cmd.Flags().BoolVar(&upPhaseRainbond, "rainbond", false, "Execute Rainbond installation phase only")

	// Storage-specific flags (fine-grained control)
	cmd.Flags().BoolVar(&upStorageLVM, "storage-lvm", false, "Configure LVM storage only")
	cmd.Flags().BoolVar(&upStorageNFS, "storage-nfs", false, "Setup NFS server only")
	cmd.Flags().BoolVar(&upStorageNFSProvisioner, "storage-nfs-provisioner", false, "Install NFS provisioner in Kubernetes only")

	// Installation options
	cmd.Flags().BoolVar(&upSkipProdCheck, "skip-production-check", false, "Skip production environment checks")
	cmd.Flags().BoolVar(&upSkipOptimize, "skip-optimize", false, "Skip system optimization")

	// Single-node mode
	cmd.Flags().BoolVar(&upSingleMode, "single", false, "Single-node installation mode (auto-generate configuration)")

	return cmd
}

func runUp(cmd *cobra.Command, args []string) error {
	// Print Rainbond ASCII art banner
	printRainbondBanner()
	fmt.Println()

	var cluster *v1alpha1.Cluster
	var mode install.InstallMode
	var err error

	// Handle single-node mode
	if upSingleMode {
		// Single-node mode: generate configuration automatically
		fmt.Println("📝 Single-node installation mode")
		fmt.Println("📝 Generating single-node configuration...")
		fmt.Println()

		cluster, err = generateAndSaveConfig(upConfig)
		if err != nil {
			return fmt.Errorf("failed to generate configuration: %w", err)
		}

		fmt.Printf("✓ Configuration file generated: %s\n\n", upConfig)
		fmt.Println("You can edit the configuration file and re-run 'roi up' to customize your installation.")
		fmt.Println()

		// Ask user if they want to continue
		fmt.Print("Continue with the generated configuration? [y/N]: ")
		var response string
		fmt.Scanln(&response)
		if response != "y" && response != "Y" && response != "yes" {
			fmt.Println("Installation cancelled. Please edit the configuration file and re-run 'roi up'.")
			return nil
		}
		fmt.Println()
	} else {
		// Normal mode: configuration file is required
		if _, err := os.Stat(upConfig); os.IsNotExist(err) {
			fmt.Printf("❌ Configuration file '%s' not found\n\n", upConfig)
			fmt.Println("Please create a cluster.yaml configuration file or use --single for single-node installation.")
			fmt.Println()
			fmt.Println("Usage:")
			fmt.Println("  roi up                    # Install using cluster.yaml")
			fmt.Println("  roi up -f config.yaml     # Install using custom config file")
			fmt.Println()
			fmt.Println("Example cluster.yaml can be found at: examples/cluster.yaml")
			return fmt.Errorf("configuration file required")
		}

		// Load existing configuration file
		cluster, mode, err = loadClusterConfig()
		if err != nil {
			return err
		}
	}

	// Determine installation mode from cluster configuration
	mode = install.DetermineMode(cluster)

	// Determine which phases to execute
	phases := determinePhases(mode, cluster)
	if len(phases) == 0 {
		return fmt.Errorf("no phases to execute")
	}

	// Display installation plan
	displayInstallationPlan(cluster, mode, phases)

	// Confirm installation
	if !confirmInstallation() {
		fmt.Println("Installation cancelled.")
		return nil
	}

	// Check and download offline packages if needed (online mode)
	packageMode := install.DetectPackageMode(cluster)
	if packageMode == install.PackageModeOnline {
		fmt.Println("\n📦 Online mode detected, checking offline packages...")
		if err := ensureOfflinePackages(cluster); err != nil {
			return fmt.Errorf("failed to ensure offline packages: %w", err)
		}
	}

	// Execute installation
	fmt.Println("\n🔧 Starting installation...")
	if len(cluster.Hosts) == 1 {
		fmt.Println("Mode: Single-node")
	} else {
		fmt.Println("Mode: Multi-node cluster")
	}
	fmt.Println()

	opts := &install.InstallOptions{
		Mode:                   mode,
		SkipProductionCheck:    upSkipProdCheck,
		SkipSystemOptimization: upSkipOptimize,
		DryRun:                 false,
		Verbose:                debug,
	}

	executor, err := install.NewExecutor(cluster, opts)
	if err != nil {
		return fmt.Errorf("failed to create executor: %w", err)
	}
	defer executor.Cleanup()

	// Execute selected phases
	if err := executePhases(executor, phases); err != nil {
		return fmt.Errorf("installation failed: %w", err)
	}

	// Show success message
	showSuccessMessage(cluster, mode)

	return nil
}

// generateAndSaveConfig generates a single-node configuration and saves it to file
func generateAndSaveConfig(configPath string) (*v1alpha1.Cluster, error) {
	// Get hostname
	hostname, err := os.Hostname()
	if err != nil {
		hostname = "node1"
	}

	// Detect primary IP address
	hostIP := detectPrimaryIP()
	if hostIP == "" {
		// Fallback to hostname if IP detection fails
		hostIP = hostname
	}

	fmt.Printf("Host Information:\n")
	fmt.Printf("  - Name: %s\n", hostname)
	fmt.Printf("  - IP Address: %s\n", hostIP)
	fmt.Printf("  - Installation: Local (no SSH required)\n")
	fmt.Println()

	// Generate single-node configuration
	cluster := v1alpha1.GenerateSingleNodeConfig(hostIP, "root", hostname)

	// Apply defaults
	cluster.ApplyDefaults()
	cluster.AutoInfer()

	// Save configuration to file (need to clear kubernetes field for YAML output)
	// Create a copy for saving
	clusterForSave := *cluster
	clusterForSave.Kubernetes = v1alpha1.KubernetesConfig{} // Clear kubernetes field to avoid writing defaults

	data, err := v1alpha1.MarshalYAML(&clusterForSave)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal configuration: %w", err)
	}

	if err := os.WriteFile(configPath, data, 0644); err != nil {
		return nil, fmt.Errorf("failed to write configuration file: %w", err)
	}

	// Return the cluster with full defaults applied (not the saved version)
	return cluster, nil
}

// loadClusterConfig loads cluster configuration from file
func loadClusterConfig() (*v1alpha1.Cluster, install.InstallMode, error) {
	// Determine config file path
	configFile := upConfig
	if configFile == "" {
		// Try default config files
		if _, err := os.Stat("cluster.yaml"); err == nil {
			configFile = "cluster.yaml"
		} else if _, err := os.Stat("config.yaml"); err == nil {
			configFile = "config.yaml"
		} else {
			return nil, "", fmt.Errorf("no configuration file found (tried: cluster.yaml, config.yaml)\nPlease specify with -f flag or create cluster.yaml")
		}
	}

	fmt.Printf("📝 Loading configuration from %s...\n", configFile)

	cluster, err := v1alpha1.LoadConfig(configFile)
	if err != nil {
		return nil, "", fmt.Errorf("failed to load configuration: %w", err)
	}

	fmt.Printf("✓ Configuration loaded\n")

	// Validate configuration
	fmt.Print("🔍 Validating configuration... ")
	if err := cluster.Validate(); err != nil {
		fmt.Println("✗ FAILED")
		return nil, "", fmt.Errorf("configuration validation failed: %w", err)
	}
	fmt.Println("✓")

	fmt.Printf("  Hosts: %d\n\n", len(cluster.Hosts))

	// Determine mode
	mode := install.DetermineMode(cluster)

	// Validate mode compatibility
	if err := install.ValidateMode(mode, cluster); err != nil {
		return nil, "", fmt.Errorf("mode validation failed: %w", err)
	}

	return cluster, mode, nil
}

// determinePhases determines which phases to execute based on flags
func determinePhases(mode install.InstallMode, cluster *v1alpha1.Cluster) []string {
	// Check if any phase flag is specified
	hasPhaseFlags := upPhaseCheck || upPhaseOptimize || upPhaseRKE2 ||
		upPhaseMySQL || /* upPhaseHarbor || */ upPhaseRainbond

	// Check if any storage-specific flag is specified
	hasStorageFlags := upStorageLVM || upStorageNFS || upStorageNFSProvisioner

	// If no flags specified, execute all required phases
	if !hasPhaseFlags && !hasStorageFlags {
		return install.GetRequiredPhases(mode, cluster)
	}

	// Build custom phase list based on flags
	var phases []string

	if upPhaseCheck {
		phases = append(phases, "check")
	}
	if upPhaseOptimize {
		phases = append(phases, "optimize")
	}
	if upPhaseRKE2 {
		phases = append(phases, "rke2")
	}
	if upPhaseMySQL {
		if cluster.Database.MySQL.Enabled {
			phases = append(phases, "mysql")
		} else {
			fmt.Println("⚠️  Warning: --mysql specified but MySQL is not enabled in config")
		}
	}
	// TODO: Harbor installation - to be implemented later
	// if upPhaseHarbor {
	// 	if cluster.Registry.Harbor.Enabled {
	// 		phases = append(phases, "harbor")
	// 	} else {
	// 		fmt.Println("⚠️  Warning: --harbor specified but Harbor is not enabled in config")
	// 	}
	// }
	if upPhaseRainbond {
		phases = append(phases, "rainbond")
	}

	// Handle storage-specific flags
	if upStorageLVM {
		if cluster.Storage.LVM.Enabled {
			phases = append(phases, "storage-lvm")
		} else {
			fmt.Println("⚠️  Warning: --storage-lvm specified but LVM is not enabled in config")
		}
	}
	if upStorageNFS {
		if cluster.Storage.NFS.Enabled {
			phases = append(phases, "storage-nfs")
		} else {
			fmt.Println("⚠️  Warning: --storage-nfs specified but NFS is not enabled in config")
		}
	}
	if upStorageNFSProvisioner {
		if cluster.Storage.NFS.Enabled {
			phases = append(phases, "storage-nfs-provisioner")
		} else {
			fmt.Println("⚠️  Warning: --storage-nfs-provisioner specified but NFS is not enabled in config")
		}
	}

	return phases
}

// displayInstallationPlan shows what will be installed
func displayInstallationPlan(cluster *v1alpha1.Cluster, mode install.InstallMode, phases []string) {
	fmt.Println("📋 Installation Plan:")
	fmt.Printf("  Mode: %s\n", mode)
	fmt.Printf("  %s\n", install.GetModeDescription(mode))
	fmt.Println("\n  Phases to Execute:")
	for i, phase := range phases {
		fmt.Printf("    %d. %s\n", i+1, phase)
	}

	fmt.Println("\n  Components:")
	fmt.Printf("    - Kubernetes: %s (mirror: %s)\n", cluster.Kubernetes.Version, cluster.Kubernetes.Mirror)

	if cluster.Storage.NFS.Enabled {
		if cluster.IsSingleNodeMode() {
			fmt.Printf("    - Storage: NFS [default] (server: %s, path: %s)\n", cluster.GetNFSServerIP(), cluster.Storage.NFS.SharePath)
		} else {
			fmt.Printf("    - Storage: NFS (server: %s, path: %s)\n", cluster.GetNFSServerIP(), cluster.Storage.NFS.SharePath)
		}
	} else {
		fmt.Println("    - Storage: Local path provisioner")
	}

	if cluster.Database.MySQL.Enabled {
		fmt.Println("    - Database: External MySQL cluster")
	} else {
		fmt.Println("    - Database: Rainbond built-in")
	}

	if cluster.Registry.Harbor.Enabled {
		fmt.Printf("    - Registry: Harbor %s\n", cluster.Registry.Harbor.Version)
	} else {
		fmt.Println("    - Registry: Rainbond built-in")
	}

	fmt.Printf("    - Rainbond: %s\n", cluster.Rainbond.Version)
	fmt.Println()

	// Show warnings
	if upSkipProdCheck && mode == install.ModeProduction {
		fmt.Println("⚠️  WARNING: Production checks will be skipped!")
		fmt.Println("   This is NOT recommended for production deployments.\n")
	}
}

// executePhases executes the selected installation phases
func executePhases(executor *install.Executor, phases []string) error {
	for i, phase := range phases {
		fmt.Printf("\n[%d/%d] Executing phase: %s\n", i+1, len(phases), phase)
		fmt.Println("---")

		if err := executePhase(executor, phase); err != nil {
			return fmt.Errorf("phase %s failed: %w", phase, err)
		}

		fmt.Printf("✓ Phase %s completed\n", phase)
	}
	return nil
}

// executePhase executes a single phase using reflection to call executor method
func executePhase(executor *install.Executor, phase string) error {
	// Map phase names to executor methods
	switch phase {
	case "check":
		return executor.ExecutePhase("check")
	case "lvm":
		return executor.ExecutePhase("lvm")
	case "optimize":
		return executor.ExecutePhase("optimize")
	case "rke2":
		return executor.ExecutePhase("rke2")
	case "nfs":
		return executor.ExecutePhase("nfs")
	case "mysql":
		return executor.ExecutePhase("mysql")
	case "harbor":
		return executor.ExecutePhase("harbor")
	case "rainbond":
		return executor.ExecutePhase("rainbond")
	// Storage-specific phases
	case "storage-lvm":
		return executor.ExecutePhase("storage-lvm")
	case "storage-nfs":
		return executor.ExecutePhase("storage-nfs")
	case "storage-nfs-provisioner":
		return executor.ExecutePhase("storage-nfs-provisioner")
	default:
		return fmt.Errorf("unknown phase: %s", phase)
	}
}

// showSuccessMessage displays post-installation information
func showSuccessMessage(cluster *v1alpha1.Cluster, mode install.InstallMode) {
	fmt.Println()
	fmt.Println("✅ Installation completed successfully!")
	fmt.Println()
	fmt.Println("📝 Next Steps:")

	// Get access IP (use gateway node IP)
	accessIP := "localhost"

	// Priority 1: Use configured Gateway nodes
	gatewayHosts := cluster.GetGatewayHosts()
	if len(gatewayHosts) > 0 {
		accessIP = gatewayHosts[0].Address
	} else {
		// Priority 2: Use first Master node as fallback
		masterHosts := cluster.GetMasterHosts()
		if len(masterHosts) > 0 {
			accessIP = masterHosts[0].Address
		}
	}

	if accessIP == "127.0.0.1" {
		accessIP = "localhost"
	}

	fmt.Println("  1. Access Rainbond console:")
	fmt.Printf("     http://%s:7070\n", accessIP)
	fmt.Println()
	fmt.Println("  2. Check cluster status:")
	fmt.Println("     kubectl get nodes")
	fmt.Println("     kubectl get pods -n rbd-system")
	fmt.Println()
}

// confirmInstallation prompts user to confirm installation
func confirmInstallation() bool {
	fmt.Print("Continue with installation? [y/N]: ")
	var response string
	fmt.Scanln(&response)

	return response == "y" || response == "Y" || response == "yes" || response == "Yes"
}

// printRainbondBanner prints the Rainbond ASCII art logo
func printRainbondBanner() {
	banner := `
 ██████╗  █████╗ ██╗███╗   ██╗██████╗  ██████╗ ███╗   ██╗██████╗
 ██╔══██╗██╔══██╗██║████╗  ██║██╔══██╗██╔═══██╗████╗  ██║██╔══██╗
 ██████╔╝███████║██║██╔██╗ ██║██████╔╝██║   ██║██╔██╗ ██║██║  ██║
 ██╔══██╗██╔══██║██║██║╚██╗██║██╔══██╗██║   ██║██║╚██╗██║██║  ██║
 ██║  ██║██║  ██║██║██║ ╚████║██████╔╝╚██████╔╝██║ ╚████║██████╔╝
 ╚═╝  ╚═╝╚═╝  ╚═╝╚═╝╚═╝  ╚═══╝╚═════╝  ╚═════╝ ╚═╝  ╚═══╝╚═════╝

             Rainbond Offline Installer (ROI)
             Version: v1.0.0 | Built with Go 1.24
           ========================================
`
	fmt.Println(banner)
}

// detectPrimaryIP detects the primary non-loopback IP address of the host
func detectPrimaryIP() string {
	// Get all network interfaces
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}

	// Iterate through addresses to find a valid non-loopback IP
	for _, addr := range addrs {
		// Check if it's an IP address (not a network address)
		if ipNet, ok := addr.(*net.IPNet); ok && !ipNet.IP.IsLoopback() {
			// Prefer IPv4 addresses
			if ipNet.IP.To4() != nil {
				return ipNet.IP.String()
			}
		}
	}

	return ""
}

// ensureOfflinePackages checks and downloads offline packages if needed
func ensureOfflinePackages(cluster *v1alpha1.Cluster) error {
	outputDir := cluster.InstallMode.OfflinePkgDir
	if outputDir == "" {
		outputDir = "./offline-packages"
	}
	// excludeSourceBuild=true: roi up 不下载源码构建包，需要单独使用 roi addon sourcebuild
	return runDownload(outputDir, nil, false, true, cluster.Kubernetes.Version, cluster.Rainbond.Version, "", false, true)
}
