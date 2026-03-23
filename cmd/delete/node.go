package delete

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	deletenode "github.com/rainbond/rainbond-offline-installer/pkg/delete/node"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// newDeleteNodeCmd creates the delete node command
func newDeleteNodeCmd() *cobra.Command {
	var configFile string

	cmd := &cobra.Command{
		Use:   "node <node-name>",
		Short: "Delete a node from the cluster",
		Long: `Delete a node from the RKE2 cluster and completely remove RKE2.

This will:
  1. Validate the node exists in cluster configuration
  2. Delete node password secret to avoid rejoin errors
  3. Drain the node (evict all pods) with confirmation if pods exist
  4. Delete the node from Kubernetes cluster
  5. Stop RKE2 service on the node
  6. Uninstall RKE2 and clean up all data

Examples:
  # Delete node and completely remove RKE2
  roi delete node worker-1`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			nodeName := args[0]
			return runDeleteNode(configFile, nodeName)
		},
	}

	cmd.Flags().StringVarP(&configFile, "config", "c", "cluster.yaml", "Path to cluster configuration file")

	return cmd
}

func runDeleteNode(configFile, nodeName string) error {
	logger.Log.Infof("🗑️  Deleting Node: %s", nodeName)
	logger.Log.Info(strings.Repeat("=", 50))

	// 1. Load cluster configuration
	logger.Log.Infof("Loading cluster configuration from %s...", configFile)
	cluster, err := v1alpha1.LoadConfig(configFile)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	// 2. Validate cluster config
	if err := cluster.Validate(); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}

	logger.Log.Success("Configuration loaded\n")

	// 3. Create SSH manager
	sshManager := scope.NewSSHManager()
	defer sshManager.Close()

	// 4. Create cluster scope
	clusterScope := &scope.ClusterScope{
		Cluster:    cluster,
		SSHManager: sshManager,
	}

	// 5. Execute delete (always purge - complete removal)
	if err := deletenode.DeleteNode(clusterScope, nodeName); err != nil {
		return fmt.Errorf("failed to delete node: %w", err)
	}

	fmt.Println()
	logger.Log.Info(strings.Repeat("=", 50))
	logger.Log.Success("Node Deletion Completed")
	return nil
}
