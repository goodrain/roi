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

	// 1. Load cluster configuration first
	logger.Log.Infof("Loading cluster configuration from %s...", configFile)
	cluster, err := v1alpha1.LoadConfig(configFile)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	// 2. Validate cluster config
	if err := cluster.Validate(); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}

	logger.Log.Success("Configuration loaded")

	// 3. Show what will be deleted
	allHosts := cluster.GetAllHosts()
	fmt.Println()
	logger.Log.Warn("⚠️  WARNING: This will DELETE the entire cluster!")
	fmt.Println()
	logger.Log.Warn("This operation is IRREVERSIBLE and will:")
	logger.Log.Step("Uninstall Rainbond (if installed)")
	logger.Log.Step("Stop all RKE2 services on all nodes")
	logger.Log.Step("Uninstall RKE2 from all nodes")
	logger.Log.Step("Remove all Kubernetes data")
	logger.Log.Step("Clean up NFS data directories")
	fmt.Println()
	logger.Log.Infof("The following %d node(s) will be affected:", len(allHosts))
	for _, host := range allHosts {
		logger.Log.Infof("  - %s (%s)", host.Name, host.Address)
	}
	fmt.Println()
	fmt.Print("Continue with deletion? [y/N]: ")

	var response string
	fmt.Scanln(&response)
	fmt.Println()

	response = strings.ToLower(strings.TrimSpace(response))
	if response != "y" {
		logger.Log.Info("Cluster deletion cancelled")
		return nil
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
	if err := clusterdelete.DeleteCluster(clusterScope); err != nil {
		return fmt.Errorf("failed to delete cluster: %w", err)
	}

	// 7. Show deletion summary
	fmt.Println()
	logger.Log.Info(strings.Repeat("=", 50))
	logger.Log.Success("Cluster Deletion Completed")
	fmt.Println()
	logger.Log.Infof("Deleted %d node(s):", len(allHosts))
	for _, host := range allHosts {
		logger.Log.Infof("  ✓ %s (%s)", host.Name, host.Address)
	}

	return nil
}
