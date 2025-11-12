package delete

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/delete/rainbond"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"github.com/spf13/cobra"
)

func newDeleteRainbondCmd() *cobra.Command {
	var (
		configFile string
		force      bool
	)

	cmd := &cobra.Command{
		Use:   "rainbond",
		Short: "Uninstall Rainbond application from the cluster",
		Long: `Uninstall Rainbond application from the Kubernetes cluster.

This will:
  1. Uninstall Rainbond Helm release
  2. Remove Rainbond namespace (if --force is specified)
  3. Clean up Rainbond data and configurations

By default, the namespace is preserved to retain data like PVCs.
Use --force to completely remove everything including the namespace.

Examples:
  # Uninstall Rainbond (preserve namespace)
  roi delete rainbond

  # Completely remove Rainbond and its namespace
  roi delete rainbond --force`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDeleteRainbond(configFile, force)
		},
	}

	cmd.Flags().StringVarP(&configFile, "config", "c", "cluster.yaml", "Path to cluster configuration file")
	cmd.Flags().BoolVar(&force, "force", false, "Force deletion including namespace and data")

	return cmd
}

func runDeleteRainbond(configFile string, force bool) error {
	logger.Log.Info("=== Uninstalling Rainbond ===")

	// 1. Load cluster configuration
	cluster, err := v1alpha1.LoadConfig(configFile)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	// 2. Validate cluster config
	if err := cluster.Validate(); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}

	// 3. Create SSH manager
	sshManager := scope.NewSSHManager()
	defer sshManager.Close()

	// 4. Create cluster scope
	clusterScope := &scope.ClusterScope{
		Cluster:    cluster,
		SSHManager: sshManager,
	}

	// 5. Execute Rainbond uninstall
	if err := rainbond.UninstallRainbond(clusterScope, force); err != nil {
		return fmt.Errorf("failed to uninstall rainbond: %w", err)
	}

	logger.Log.Success("✓ Rainbond uninstalled successfully")

	if !force {
		logger.Log.Info("")
		logger.Log.Info("Namespace 'rbd-system' is preserved.")
		logger.Log.Info("To completely remove Rainbond including data:")
		logger.Log.Info("  roi delete rainbond --force")
	}

	return nil
}
