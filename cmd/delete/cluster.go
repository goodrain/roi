package delete

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	clusterdelete "github.com/rainbond/rainbond-offline-installer/pkg/delete/cluster"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"github.com/spf13/cobra"
)

func newDeleteClusterCmd() *cobra.Command {
	var configFile string

	cmd := &cobra.Command{
		Use:   "cluster",
		Short: "Delete the entire RKE2 cluster",
		Long: `Delete the entire RKE2 cluster including all nodes and components.

⚠️  WARNING: This is a destructive operation!

This will:
  1. Uninstall Rainbond (if installed)
  2. Stop all RKE2 services on all nodes (concurrent)
  3. Uninstall RKE2 from all nodes (concurrent)
  4. Clean up all data and configurations

You will be prompted for confirmation before deletion starts.

Examples:
  # Delete entire cluster
  roi delete cluster`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDeleteCluster(configFile)
		},
	}

	cmd.Flags().StringVarP(&configFile, "config", "c", "cluster.yaml", "Path to cluster configuration file")

	return cmd
}

func runDeleteCluster(configFile string) error {
	logger.Log.Info("🗑️  Rainbond Cluster Deletion")
	logger.Log.Info(strings.Repeat("=", 50))

	// 1. Confirmation prompt
	fmt.Println()
	logger.Log.Warn("⚠️  WARNING: This will DELETE the entire cluster!")
	fmt.Println()
	logger.Log.Warn("This operation is IRREVERSIBLE and will:")
	logger.Log.Step("Uninstall Rainbond (if installed)")
	logger.Log.Step("Stop all RKE2 services on all nodes")
	logger.Log.Step("Uninstall RKE2 from all nodes")
	logger.Log.Step("Remove all Kubernetes data")
	logger.Log.Step("Clean up network configurations")
	fmt.Println()
	fmt.Print("Type 'yes' to confirm deletion: ")

	var response string
	fmt.Scanln(&response)
	fmt.Println()

	if response != "yes" {
		logger.Log.Info("Cluster deletion cancelled")
		return nil
	}

	// 2. Load cluster configuration
	logger.Log.Info("Loading cluster configuration from %s...", configFile)
	cluster, err := v1alpha1.LoadConfig(configFile)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	// 3. Validate cluster config
	if err := cluster.Validate(); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}

	logger.Log.Success("Configuration loaded")
	logger.Log.Infof("Hosts: %d\n", len(cluster.Hosts))

	// 4. Create SSH manager
	sshManager := scope.NewSSHManager()
	defer sshManager.Close()

	// 5. Create cluster scope
	clusterScope := &scope.ClusterScope{
		Cluster:    cluster,
		SSHManager: sshManager,
	}

	// 6. Execute cluster deletion
	if err := clusterdelete.DeleteCluster(clusterScope); err != nil {
		return fmt.Errorf("failed to delete cluster: %w", err)
	}

	fmt.Println()
	logger.Log.Info(strings.Repeat("=", 50))
	logger.Log.Success("Cluster Deletion Completed")

	return nil
}
