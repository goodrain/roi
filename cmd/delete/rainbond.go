package delete

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/delete/rainbond"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"github.com/spf13/cobra"
)

func newDeleteRainbondCmd() *cobra.Command {
	var configFile string

	cmd := &cobra.Command{
		Use:   "rainbond",
		Short: "Uninstall Rainbond application from the cluster",
		Long: `Uninstall Rainbond application from the Kubernetes cluster.

This will:
  1. Uninstall Rainbond Helm release
  2. Remove Rainbond namespace and all data (PVCs, ConfigMaps, Secrets)
  3. Delete Persistent Volumes (PVs) bound to Rainbond
  4. Delete Custom Resource Definitions (CRDs) for Rainbond and APISIX
  5. Clean up /opt/rainbond directory on all nodes (with confirmation)
  6. Clean up Helm configurations

Examples:
  # Completely remove Rainbond and its data
  roi delete rainbond`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDeleteRainbond(configFile)
		},
	}

	cmd.Flags().StringVarP(&configFile, "config", "c", "cluster.yaml", "Path to cluster configuration file")

	return cmd
}

func runDeleteRainbond(configFile string) error {
	logger.Log.Info("🗑️  Rainbond Uninstallation")
	logger.Log.Info(strings.Repeat("=", 50))

	// 1. Load cluster configuration
	logger.Log.Info("Loading cluster configuration from %s...", configFile)
	cluster, err := v1alpha1.LoadConfig(configFile)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	// 2. Validate cluster config
	if err := cluster.Validate(); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}

	logger.Log.Success("Configuration loaded")
	logger.Log.Infof("Hosts: %d\n", len(cluster.Hosts))

	// 3. Create SSH manager
	sshManager := scope.NewSSHManager()
	defer sshManager.Close()

	// 4. Create cluster scope
	clusterScope := &scope.ClusterScope{
		Cluster:    cluster,
		SSHManager: sshManager,
	}

	// 5. Execute Rainbond uninstall (always force delete - remove namespace and data)
	if err := rainbond.UninstallRainbond(clusterScope, true); err != nil {
		return fmt.Errorf("failed to uninstall rainbond: %w", err)
	}

	fmt.Println()
	logger.Log.Info(strings.Repeat("=", 50))
	logger.Log.Success("Rainbond Uninstallation Completed")

	return nil
}
