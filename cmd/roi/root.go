package roi

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/cmd/add"
	"github.com/rainbond/rainbond-offline-installer/cmd/addon"
	"github.com/rainbond/rainbond-offline-installer/cmd/delete"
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
		Long: `Rainbond Offline Installer (ROI) is a powerful CLI tool for deploying production-ready Rainbond clusters on Kubernetes.

Quick Start:
  # Install cluster (auto-generates cluster.yaml for single-node if not exists)
  roi up

  # Use custom configuration file
  roi up -f cluster.yaml

For more information:
  roi <command> --help
  https://www.rainbond.com/docs/installation/offline/roi/quickstart`,
		Version: "v1.0.0",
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
	cmd.AddCommand(NewVersionCommand())
	cmd.AddCommand(add.NewAddCmd())
	cmd.AddCommand(delete.NewDeleteCmd())
	cmd.AddCommand(addon.NewAddonCmd())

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
             Version: v1.0.0 | Built with Go 1.24
             ========================================
`
	fmt.Println(banner)
	fmt.Println("✨ Features:")
	fmt.Println("  • Dual-mode Installation (Standalone / Production Cluster)")
	fmt.Println("  • Automatic Production Environment Checks (Hardware / Disk I/O / Network)")
	fmt.Println("  • Kubernetes Cluster HA Deployment")
	fmt.Println("  • NFS Storage")
	fmt.Println("  • MySQL Master-slave Replication Cluster")
	fmt.Println("  • Rainbond Cluster")
	fmt.Println()
	fmt.Println("📚 Documentation: https://www.rainbond.com/docs")
	fmt.Println()
}
