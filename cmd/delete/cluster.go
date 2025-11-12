package delete

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	clusterdelete "github.com/rainbond/rainbond-offline-installer/pkg/delete/cluster"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"github.com/spf13/cobra"
)

func newDeleteClusterCmd() *cobra.Command {
	var (
		configFile string
		force      bool
		skipConfirm bool
	)

	cmd := &cobra.Command{
		Use:   "cluster",
		Short: "Delete the entire RKE2 cluster",
		Long: `Delete the entire RKE2 cluster including all nodes and components.

⚠️  WARNING: This is a destructive operation!

This will:
  1. Uninstall Rainbond (if installed)
  2. Stop all RKE2 services on all nodes
  3. Uninstall RKE2 from all nodes
  4. Clean up all data and configurations
  5. Remove network configurations

By default, you will be prompted for confirmation.
Use --skip-confirm to bypass the confirmation prompt.
Use --force to completely remove all data including etcd.

Examples:
  # Delete cluster with confirmation
  roi delete cluster

  # Delete cluster without confirmation
  roi delete cluster --skip-confirm

  # Force delete including all data
  roi delete cluster --force --skip-confirm`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDeleteCluster(configFile, force, skipConfirm)
		},
	}

	cmd.Flags().StringVarP(&configFile, "config", "c", "cluster.yaml", "Path to cluster configuration file")
	cmd.Flags().BoolVar(&force, "force", false, "Force deletion including all data")
	cmd.Flags().BoolVar(&skipConfirm, "skip-confirm", false, "Skip confirmation prompt")

	return cmd
}

func runDeleteCluster(configFile string, force, skipConfirm bool) error {
	logger.Log.Info("=== Deleting Cluster ===")

	// 1. Confirmation prompt (unless skipped)
	if !skipConfirm {
		logger.Log.Warn("⚠️  WARNING: This will DELETE the entire cluster!")
		logger.Log.Warn("This operation is IRREVERSIBLE and will:")
		logger.Log.Warn("  - Stop all RKE2 services")
		logger.Log.Warn("  - Uninstall RKE2 from all nodes")
		logger.Log.Warn("  - Remove all Kubernetes data")
		logger.Log.Warn("  - Clean up network configurations")
		if force {
			logger.Log.Warn("  - Delete all etcd data (--force enabled)")
		}
		logger.Log.Info("")
		logger.Log.Info("Type 'yes' to confirm deletion:")

		var response string
		fmt.Scanln(&response)

		if response != "yes" {
			logger.Log.Info("Cluster deletion cancelled")
			return nil
		}
	}

	// 2. Load cluster configuration
	cluster, err := v1alpha1.LoadConfig(configFile)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	// 3. Validate cluster config
	if err := cluster.Validate(); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}

	// 4. Create SSH manager
	sshManager := scope.NewSSHManager()
	defer sshManager.Close()

	// 5. Create cluster scope
	clusterScope := &scope.ClusterScope{
		Cluster:    cluster,
		SSHManager: sshManager,
	}

	// 6. Execute cluster deletion
	if err := clusterdelete.DeleteCluster(clusterScope, force); err != nil {
		return fmt.Errorf("failed to delete cluster: %w", err)
	}

	logger.Log.Success("✓ Cluster deleted successfully")
	logger.Log.Info("")
	logger.Log.Info("All RKE2 services have been stopped and uninstalled.")
	logger.Log.Info("All Kubernetes data has been removed from all nodes.")

	return nil
}
