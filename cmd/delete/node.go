package delete

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	deletenode "github.com/rainbond/rainbond-offline-installer/pkg/delete/node"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// newDeleteNodeCmd creates the delete node command
func newDeleteNodeCmd() *cobra.Command {
	var (
		configFile string
		purge      bool
	)

	cmd := &cobra.Command{
		Use:   "node <node-name>",
		Short: "Delete a node from the cluster",
		Long: `Delete a node from the RKE2 cluster.

By default, removes node from cluster but keeps RKE2 installed for quick rejoining.
This also deletes the node password secret to avoid "Node password rejected" errors.

Use --purge to completely remove RKE2 and all data.

Examples:
  # Remove node from cluster (can rejoin later)
  roi delete node worker-1

  # Completely remove node and RKE2
  roi delete node worker-1 --purge`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			nodeName := args[0]
			return runDeleteNode(configFile, nodeName, purge)
		},
	}

	cmd.Flags().StringVarP(&configFile, "config", "c", "cluster.yaml", "Path to cluster configuration file")
	cmd.Flags().BoolVar(&purge, "purge", false, "Completely remove RKE2 and data")

	return cmd
}

func runDeleteNode(configFile, nodeName string, purge bool) error {
	logger.Log.Infof("=== Deleting Node: %s ===", nodeName)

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

	// 5. Execute delete
	if err := deletenode.DeleteNode(clusterScope, nodeName, purge); err != nil {
		return fmt.Errorf("failed to delete node: %w", err)
	}

	logger.Log.Success("=== Node Deletion Completed ===")
	return nil
}
