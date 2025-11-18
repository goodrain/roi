package roi

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/cmd/add"
	"github.com/rainbond/rainbond-offline-installer/cmd/delete"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/spf13/cobra"
)

var (
	debug bool
)

// NewRootCommand creates the root command for ROI CLI
func NewRootCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "roi",
		Short: "Rainbond Offline Installer - Deploy Rainbond clusters with ease",
		Long: `Rainbond Offline Installer (ROI) is a powerful CLI tool for deploying
production-ready Rainbond clusters on Kubernetes.

ROI v2.0 Features:
  - Single-node and production-mode installations
  - Comprehensive production environment checks
  - Automatic configuration validation
  - Support for Harbor registry and MySQL cluster
  - NFS storage provisioning
  - Step-by-step progress tracking

Quick Start:
  # Install cluster (auto-generates cluster.yaml for single-node if not exists)
  roi up

  # Use custom configuration file
  roi up -f production.yaml

For more information:
  roi <command> --help
  https://www.rainbond.com/docs`,
		Version: "v2.0.0",
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			// Initialize logger before any command runs
			return initLogger()
		},
	}

	// Persistent flags available to all commands
	cmd.PersistentFlags().BoolVarP(&debug, "debug", "d", false, "Enable debug output (detailed logging)")

	// Add subcommands
	cmd.AddCommand(NewUpCommand())
	cmd.AddCommand(NewDownloadCommand())
	cmd.AddCommand(NewCheckCommand())
	cmd.AddCommand(NewVersionCommand())
	cmd.AddCommand(add.NewAddCmd())
	cmd.AddCommand(delete.NewDeleteCmd())

	// Disable default completion command
	cmd.CompletionOptions.DisableDefaultCmd = true

	return cmd
}

// initLogger initializes the global logger with configuration from flags
func initLogger() error {
	logger.Init(logger.Config{
		Debug:   debug,
		NoColor: false, // Always use colors for better UX
	})

	if debug {
		logger.Log.Info("Debug mode enabled")
	}

	return nil
}

// NewCheckCommand creates the 'roi check' command for environment checks
func NewCheckCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Run environment and production checks",
		Long: `Run various checks to validate the environment before installation.

Available checks:
  roi check basic        : Basic environment check (SSH, OS, packages)
  roi check production   : Production environment check (hardware, IO, network)
  roi check config       : Validate configuration file

Example:
  # Check configuration file
  roi check config --config cluster.yaml

  # Run production checks
  roi check production --config cluster.yaml`,
	}

	// Add subcommands
	cmd.AddCommand(newCheckConfigCommand())
	cmd.AddCommand(newCheckProductionCommand())

	return cmd
}

func newCheckConfigCommand() *cobra.Command {
	var configFile string

	cmd := &cobra.Command{
		Use:   "config",
		Short: "Validate cluster configuration file",
		Long: `Validate a cluster configuration file for syntax and logical errors.

This command checks:
  - YAML syntax
  - Required fields
  - Role group consistency
  - Component dependencies
  - Threshold validations

Example:
  roi check config --config cluster.yaml`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCheckConfig(configFile)
		},
	}

	cmd.Flags().StringVarP(&configFile, "config", "c", "", "Configuration file to validate")
	cmd.MarkFlagRequired("config")

	return cmd
}

func newCheckProductionCommand() *cobra.Command {
	var (
		configFile string
		reportDir  string
	)

	cmd := &cobra.Command{
		Use:   "production",
		Short: "Run production environment checks",
		Long: `Run comprehensive production environment checks including:
  - Hardware resources (CPU, memory, disk)
  - Disk IO performance (sequential R/W, IOPS, latency)
  - Network quality (latency, bandwidth, packet loss)

Results are saved to JSON and TXT reports.

Example:
  roi check production --config cluster.yaml
  roi check production --config cluster.yaml --report-dir ./reports`,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Printf("Running production checks for: %s\n", configFile)
			fmt.Printf("Reports will be saved to: %s\n", reportDir)
			// TODO: Implement production checks
			fmt.Println("⚠️  Production checks will be implemented in next step")
			return nil
		},
	}

	cmd.Flags().StringVarP(&configFile, "config", "c", "", "Cluster configuration file")
	cmd.Flags().StringVar(&reportDir, "report-dir", "~/.roi/reports", "Directory to save reports")
	cmd.MarkFlagRequired("config")

	return cmd
}

// NewVersionCommand creates the 'roi version' command
func NewVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version information",
		Run: func(cmd *cobra.Command, args []string) {
			printVersionBanner()
		},
	}
}

// printVersionBanner prints version information with banner
func printVersionBanner() {
	banner := `
 ██████╗  █████╗ ██╗███╗   ██╗██████╗  ██████╗ ███╗   ██╗██████╗
 ██╔══██╗██╔══██╗██║████╗  ██║██╔══██╗██╔═══██╗████╗  ██║██╔══██╗
 ██████╔╝███████║██║██╔██╗ ██║██████╔╝██║   ██║██╔██╗ ██║██║  ██║
 ██╔══██╗██╔══██║██║██║╚██╗██║██╔══██╗██║   ██║██║╚██╗██║██║  ██║
 ██║  ██║██║  ██║██║██║ ╚████║██████╔╝╚██████╔╝██║ ╚████║██████╔╝
 ╚═╝  ╚═╝╚═╝  ╚═╝╚═╝╚═╝  ╚═══╝╚═════╝  ╚═════╝ ╚═╝  ╚═══╝╚═════╝

             Rainbond Offline Installer (ROI)
             Version: v2.0.0 | Built with Go 1.21
             ========================================
`
	fmt.Println(banner)
	fmt.Println("✨ Features:")
	fmt.Println("  • 双模式安装 (单机 / 生产集群)")
	fmt.Println("  • 生产环境检查 (硬件 / 磁盘 I/O / 网络)")
	fmt.Println("  • Harbor 镜像仓库 (Helm 部署)")
	fmt.Println("  • NFS 存储配置")
	fmt.Println("  • MySQL 主从集群")
	fmt.Println("  • 配置版本: v1alpha1")
	fmt.Println()
	fmt.Println("📚 Documentation: https://www.rainbond.com/docs")
	fmt.Println()
}

func runCheckConfig(configFile string) error {
	fmt.Println("🔍 Validating Configuration")
	fmt.Println("===========================")
	fmt.Printf("File: %s\n\n", configFile)

	// 1. Load configuration
	fmt.Print("Loading configuration... ")
	cluster, err := v1alpha1.LoadConfig(configFile)
	if err != nil {
		fmt.Println("❌ FAILED")
		return fmt.Errorf("failed to load config: %w", err)
	}
	fmt.Println("✓")

	// 2. Validate configuration
	fmt.Print("Validating structure... ")
	if err := cluster.Validate(); err != nil {
		fmt.Println("❌ FAILED")
		return fmt.Errorf("validation failed: %w", err)
	}
	fmt.Println("✓")

	// 3. Apply defaults and auto-infer
	fmt.Print("Applying defaults... ")
	cluster.ApplyDefaults()
	cluster.AutoInfer()
	fmt.Println("✓")

	// 4. Display summary
	fmt.Println("\n📋 Configuration Summary:")
	fmt.Printf("  Hosts: %d\n", len(cluster.Hosts))

	mode := "Production"
	if cluster.IsSingleNodeMode() {
		mode = "Single-Node"
	}
	fmt.Printf("  Mode: %s\n", mode)

	fmt.Println("\n  Role Groups:")
	if len(cluster.RoleGroups.Etcd) > 0 {
		fmt.Printf("    - Etcd: %v\n", cluster.RoleGroups.Etcd)
	}
	if len(cluster.RoleGroups.Master) > 0 {
		fmt.Printf("    - Master: %v\n", cluster.RoleGroups.Master)
	}
	if len(cluster.RoleGroups.Worker) > 0 {
		fmt.Printf("    - Worker: %v\n", cluster.RoleGroups.Worker)
	}
	if len(cluster.RoleGroups.RbdGateway) > 0 {
		fmt.Printf("    - Rainbond Gateway: %v\n", cluster.RoleGroups.RbdGateway)
	}
	if len(cluster.RoleGroups.RbdChaos) > 0 {
		fmt.Printf("    - Rainbond Chaos: %v\n", cluster.RoleGroups.RbdChaos)
	}
	if len(cluster.RoleGroups.NFSServer) > 0 {
		fmt.Printf("    - NFS Server: %v\n", cluster.RoleGroups.NFSServer)
	}
	if len(cluster.RoleGroups.Registry) > 0 {
		fmt.Printf("    - Registry: %v\n", cluster.RoleGroups.Registry)
	}

	fmt.Println("\n  Components:")
	fmt.Printf("    - Kubernetes: %s (mirror: %s)\n", cluster.Kubernetes.Version, cluster.Kubernetes.Mirror)

	if cluster.Storage.NFS.Enabled {
		fmt.Printf("    - NFS: Enabled (server: %s)\n", cluster.GetNFSServerIP())
	}

	if cluster.Registry.Harbor.Enabled {
		fmt.Printf("    - Harbor: Enabled (%s)\n", cluster.Registry.Harbor.Version)
	}

	if cluster.Database.MySQL.Enabled {
		fmt.Println("    - MySQL: Enabled (external)")
	}

	fmt.Printf("    - Rainbond: %s\n", cluster.Rainbond.Version)

	fmt.Println("\n✅ Configuration is valid!")

	return nil
}
