package roi

import (
	"fmt"
	"os"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/install"
	"github.com/spf13/cobra"
)

var (
	// Installation mode
	upSingle bool
	upConfig string

	// Phase execution flags
	upPhaseCheck    bool
	upPhaseOptimize bool
	upPhaseRKE2     bool
	upPhaseMySQL    bool
	upPhaseHarbor   bool
	upPhaseRainbond bool

	// Storage-specific flags (fine-grained control)
	upStorageLVM             bool
	upStorageNFS             bool
	upStorageNFSProvisioner  bool

	// Installation options
	upSkipProdCheck bool
	upSkipOptimize  bool

	// Version options (only for --single mode)
	upK8sVersion      string
	upRainbondVersion string
)

// NewUpCommand creates the 'roi up' command for cluster installation
func NewUpCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "up",
		Short: "Install Rainbond cluster",
		Long: `Install Rainbond cluster in single-node or multi-node mode.

Single-Node Mode:
  Install Rainbond on the local machine without SSH authentication.
  All components run on the current server.

  Example:
    roi up --single

Cluster Mode:
  Install Rainbond cluster from configuration file.
  Default configuration file: ./cluster.yaml

  Examples:
    roi up                    # Use default cluster.yaml
    roi up -f production.yaml # Use custom config file

Phase Execution:
  Execute specific installation phases independently.

  Examples:
    roi up --check                     # Only run environment checks
    roi up --optimize                  # Only optimize system
    roi up --rke2                      # Only install RKE2
    roi up --rainbond                  # Only install Rainbond

  Available phases:
    --check      : Environment validation
    --optimize   : System optimization
    --rke2       : RKE2 Kubernetes installation
    --mysql      : MySQL cluster installation
    --harbor     : Harbor registry installation
    --rainbond   : Rainbond platform installation

Storage Operations:
  Execute storage-specific operations independently.

  Examples:
    roi up --storage-lvm               # Configure LVM storage on all nodes
    roi up --storage-nfs               # Setup NFS server
    roi up --storage-nfs-provisioner   # Install NFS provisioner in K8s

  Available storage operations:
    --storage-lvm               : Auto-configure LVM (scan disks, create VG/LV)
    --storage-nfs               : Setup NFS server
    --storage-nfs-provisioner   : Install NFS CSI provisioner

Requirements:
  - Must run as root user
  - For single-node: Ubuntu 20.04+, CentOS 7+, minimum 4C8G
  - For cluster: Prepare cluster.yaml configuration file`,
		RunE: runUp,
	}

	// Mode flags
	cmd.Flags().BoolVar(&upSingle, "single", false, "Single-node installation mode (local machine, no SSH)")
	cmd.Flags().StringVarP(&upConfig, "file", "f", "", "Cluster configuration file (default: cluster.yaml)")

	// Phase execution flags
	cmd.Flags().BoolVar(&upPhaseCheck, "check", false, "Execute check phase only")
	cmd.Flags().BoolVar(&upPhaseOptimize, "optimize", false, "Execute system optimization phase only")
	cmd.Flags().BoolVar(&upPhaseRKE2, "rke2", false, "Execute RKE2 installation phase only")
	cmd.Flags().BoolVar(&upPhaseMySQL, "mysql", false, "Execute MySQL installation phase only")
	cmd.Flags().BoolVar(&upPhaseHarbor, "harbor", false, "Execute Harbor installation phase only")
	cmd.Flags().BoolVar(&upPhaseRainbond, "rainbond", false, "Execute Rainbond installation phase only")

	// Storage-specific flags (fine-grained control)
	cmd.Flags().BoolVar(&upStorageLVM, "storage-lvm", false, "Configure LVM storage only")
	cmd.Flags().BoolVar(&upStorageNFS, "storage-nfs", false, "Setup NFS server only")
	cmd.Flags().BoolVar(&upStorageNFSProvisioner, "storage-nfs-provisioner", false, "Install NFS provisioner in Kubernetes only")

	// Installation options
	cmd.Flags().BoolVar(&upSkipProdCheck, "skip-production-check", false, "Skip production environment checks")
	cmd.Flags().BoolVar(&upSkipOptimize, "skip-optimize", false, "Skip system optimization")

	// Version options (only for single mode)
	cmd.Flags().StringVar(&upK8sVersion, "k8s-version", "v1.30.4+rke2r1", "Kubernetes version (single mode only)")
	cmd.Flags().StringVar(&upRainbondVersion, "rainbond-version", "v6.3.4-release", "Rainbond version (single mode only)")

	return cmd
}

func runUp(cmd *cobra.Command, args []string) error {
	// Print Rainbond ASCII art banner
	printRainbondBanner()
	fmt.Println()

	var cluster *v1alpha1.Cluster
	var mode install.InstallMode
	var err error

	// Determine installation mode
	if upSingle {
		// Single-node mode: install on local machine
		cluster, mode, err = generateLocalSingleNodeConfig()
		if err != nil {
			return err
		}
	} else {
		// Cluster mode: load from configuration file
		cluster, mode, err = loadClusterConfig()
		if err != nil {
			return err
		}
	}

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

	// Execute installation
	fmt.Println("\n🔧 Starting installation...")
	if upSingle {
		fmt.Println("Mode: Single-node (local machine)")
	} else {
		fmt.Println("Mode: Cluster")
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

// generateLocalSingleNodeConfig generates configuration for local single-node installation
func generateLocalSingleNodeConfig() (*v1alpha1.Cluster, install.InstallMode, error) {
	fmt.Println("📊 Configuring single-node installation (local machine)...")

	// Get hostname
	hostname, err := os.Hostname()
	if err != nil {
		hostname = "localhost"
	}

	fmt.Printf("  Hostname: %s\n", hostname)
	fmt.Printf("  Mode: Single-node (all components on local machine)\n\n")

	// Generate configuration with actual hostname
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{
				Name:            hostname,
				Address:         hostname, // Use actual hostname instead of 127.0.0.1
				InternalAddress: hostname,
				Port:            22,
				User:            "root",
				Password:        "", // No password needed for local
				Arch:            "amd64",
			},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:    []string{hostname},
			Master:  []string{hostname},
			// Worker is not included - single node runs as server only
			Gateway: []string{hostname},
			Chaos:   []string{hostname},
		},
		Kubernetes: v1alpha1.KubernetesConfig{
			Version: upK8sVersion,
			Mirror:  "cn",
		},
		Storage: v1alpha1.StorageConfig{
			LVM: v1alpha1.LVMConfig{
				Enabled: false,
			},
			NFS: v1alpha1.NFSConfig{
				Enabled: false,
			},
		},
		Registry: v1alpha1.RegistryConfig{
			Harbor: v1alpha1.HarborConfig{
				Enabled: false,
			},
		},
		Database: v1alpha1.DatabaseConfig{
			MySQL: v1alpha1.MySQLConfig{
				Enabled: false,
			},
		},
		Rainbond: v1alpha1.RainbondConfig{
			Version:   upRainbondVersion,
			Namespace: "rbd-system",
			ImageHub: v1alpha1.ImageHubConfig{
				Enable: false, // Use built-in registry
			},
		},
	}

	// Apply defaults and auto-infer
	cluster.ApplyDefaults()
	cluster.AutoInfer()

	return cluster, install.ModeSingleNode, nil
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
		upPhaseMySQL || upPhaseHarbor || upPhaseRainbond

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
	if upPhaseHarbor {
		if cluster.Registry.Harbor.Enabled {
			phases = append(phases, "harbor")
		} else {
			fmt.Println("⚠️  Warning: --harbor specified but Harbor is not enabled in config")
		}
	}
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
		fmt.Printf("    - Storage: NFS (%s)\n", cluster.GetNFSServerIP())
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

	// Get access IP
	accessIP := "localhost"
	if len(cluster.Hosts) > 0 {
		accessIP = cluster.Hosts[0].Address
		if accessIP == "127.0.0.1" {
			accessIP = "localhost"
		}
	}

	fmt.Println("  1. Access Rainbond console:")
	fmt.Printf("     http://%s:7070\n", accessIP)
	fmt.Println()
	fmt.Println("  2. Check cluster status:")
	fmt.Println("     kubectl get nodes")
	fmt.Println("     kubectl get pods -n rbd-system")
	fmt.Println()

	if mode == install.ModeProduction {
		fmt.Println("  3. Configure monitoring and backup (recommended for production)")
		fmt.Println()
	}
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

        🚀 Rainbond 云原生应用平台 - 离线安装工具 v2.0
        ================================================
`
	fmt.Println(banner)
}
