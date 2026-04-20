package roi

import (
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/install"
	"github.com/spf13/cobra"
)

var (
	// Configuration file
	upConfig string

	// Phase execution flags
	upPhasePrepare  bool
	upPhaseRKE2     bool
	upPhaseMySQL    bool
	upPhaseRainbond bool

	// Storage-specific flags (fine-grained control)
	upStorageNFS            bool
	upStorageNFSProvisioner bool

	// Installation options
	// Single-node mode flag
	upSingleMode bool

	// Package mode flag
	upPackageMode string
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

Prepare Phase:
  Environment preparation is built into installation and runs automatically
  before component deployment.

Phase Execution:
  Execute specific installation phases independently.

  Examples:
    roi up --rke2             # Only install RKE2
    roi up --rainbond         # Only install Rainbond

  Available phases:
    --rke2       : RKE2 Kubernetes installation
    --mysql      : MySQL cluster installation
    --rainbond   : Rainbond platform installation

Storage Operations:
  Execute storage-specific operations independently.

  Examples:
    roi up --storage-nfs               # Setup NFS server
    roi up --storage-nfs-provisioner   # Install NFS provisioner

  Available storage operations:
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
	cmd.Flags().BoolVar(&upPhasePrepare, "prepare", false, "Execute prepare phase only")
	cmd.Flags().BoolVar(&upPhaseRKE2, "rke2", false, "Execute RKE2 installation phase only")
	cmd.Flags().BoolVar(&upPhaseMySQL, "mysql", false, "Execute MySQL installation phase only")
	cmd.Flags().BoolVar(&upPhaseRainbond, "rainbond", false, "Execute Rainbond installation phase only")
	_ = cmd.Flags().MarkHidden("prepare")

	// Storage-specific flags (fine-grained control)
	cmd.Flags().BoolVar(&upStorageNFS, "storage-nfs", false, "Setup NFS server only")
	cmd.Flags().BoolVar(&upStorageNFSProvisioner, "storage-nfs-provisioner", false, "Install NFS provisioner in Kubernetes only")

	// Single-node mode
	cmd.Flags().BoolVar(&upSingleMode, "single", false, "Single-node installation mode (auto-generate configuration)")
	cmd.Flags().StringVar(&upPackageMode, "mode", "online", "Package mode for roi up (online or offline)")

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

	bootstrapNode, err := validateBootstrapExecution(cluster)
	if err != nil {
		return err
	}

	// Determine which phases to execute
	phases := determinePhases(mode, cluster)
	if len(phases) == 0 {
		return fmt.Errorf("no phases to execute")
	}

	// Display installation plan
	displayInstallationPlan(cluster, mode, phases, bootstrapNode)

	// Confirm installation
	if !confirmInstallation() {
		fmt.Println("Installation cancelled.")
		return nil
	}

	packageMode, err := resolveUpPackageMode()
	if err != nil {
		return err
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
		Mode:        mode,
		PackageMode: string(packageMode),
		DryRun:      false,
		Verbose:     debug,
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

func resolveUpPackageMode() (install.PackageMode, error) {
	mode := strings.TrimSpace(strings.ToLower(upPackageMode))
	if mode == "" {
		return install.PackageModeOnline, nil
	}

	switch install.PackageMode(mode) {
	case install.PackageModeOnline, install.PackageModeOffline:
		return install.PackageMode(mode), nil
	default:
		return "", fmt.Errorf("invalid --mode %q (must be online or offline)", upPackageMode)
	}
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
	hasPhaseFlags := upPhasePrepare || upPhaseRKE2 || upPhaseMySQL || upPhaseRainbond

	// Check if any storage-specific flag is specified
	hasStorageFlags := upStorageNFS || upStorageNFSProvisioner

	// If no flags specified, execute all required phases
	if !hasPhaseFlags && !hasStorageFlags {
		return install.GetRequiredPhases(mode, cluster)
	}

	// Build custom phase list based on flags
	var phases []string

	if hasPhaseFlags {
		phases = append(phases, "prepare")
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
	if upPhaseRainbond {
		phases = append(phases, "rainbond")
	}

	// Handle storage-specific flags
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
func displayInstallationPlan(cluster *v1alpha1.Cluster, mode install.InstallMode, phases []string, bootstrapNode *v1alpha1.HostConfig) {
	fmt.Println("📋 Installation Plan:")
	fmt.Printf("  Mode: %s\n", mode)
	fmt.Printf("  %s\n", install.GetModeDescription(mode))
	if bootstrapNode != nil {
		fmt.Printf("  Bootstrap Node: %s", bootstrapNode.Name)
		if bootstrapNode.Address != "" {
			fmt.Printf(" (%s)", bootstrapNode.Address)
		}
		fmt.Println()
	}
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

	if cluster.Registry.External.Enabled {
		fmt.Printf("    - Registry: External (%s/%s)\n", cluster.Registry.External.Domain, cluster.Registry.External.Namespace)
	} else {
		fmt.Println("    - Registry: Rainbond built-in")
	}

	fmt.Printf("    - Rainbond: %s\n", cluster.Rainbond.Version)
	fmt.Println()
}

func validateBootstrapExecution(cluster *v1alpha1.Cluster) (*v1alpha1.HostConfig, error) {
	if cluster == nil {
		return nil, fmt.Errorf("cluster configuration is nil")
	}

	firstServer := cluster.GetFirstServer()
	if firstServer == nil {
		return nil, fmt.Errorf("no bootstrap node found: cluster must define at least one server node")
	}

	if !cluster.IsFullServerNode(firstServer.Name) {
		return nil, fmt.Errorf("bootstrap node %s must be a full-role node in both roleGroups.etcd and roleGroups.master", firstServer.Name)
	}

	if !isBootstrapNodeLocal(firstServer) {
		return nil, fmt.Errorf("roi up must be executed on the bootstrap node %s", firstServer.Name)
	}

	return firstServer, nil
}

func isBootstrapNodeLocal(host *v1alpha1.HostConfig) bool {
	if host == nil {
		return false
	}

	for _, candidate := range []string{host.Name, host.Address, host.InternalAddress} {
		if isLocalAddress(candidate) {
			return true
		}
	}

	return false
}

func isLocalAddress(address string) bool {
	if address == "" {
		return false
	}
	if address == "127.0.0.1" || address == "localhost" || address == "::1" {
		return true
	}

	currentHostname, err := os.Hostname()
	if err == nil && address == currentHostname {
		return true
	}

	targetIP := net.ParseIP(address)
	if targetIP == nil {
		return false
	}

	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP == nil {
			continue
		}
		if ipNet.IP.Equal(targetIP) {
			return true
		}
	}

	return false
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
	case "prepare":
		return executor.ExecutePhase("prepare")
	case "rke2":
		return executor.ExecutePhase("rke2")
	case "nfs":
		return executor.ExecutePhase("nfs")
	case "mysql":
		return executor.ExecutePhase("mysql")
	case "rainbond":
		return executor.ExecutePhase("rainbond")
	// Storage-specific phases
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
