package add

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/cluster/addnode"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"github.com/spf13/cobra"
)

func newAddNodeCmd() *cobra.Command {
	var (
		configFile  string
		skipConfirm bool
		all         bool
	)

	cmd := &cobra.Command{
		Use:   "node [node-name]",
		Short: "Add nodes to an existing cluster",
		Long: `Add nodes to an existing RKE2 cluster.

This command reads node configuration from cluster.yaml and adds the specified
node(s) to the existing cluster. The node must be defined in cluster.yaml
with appropriate roles before running this command.

This command will:
  1. Detect the current cluster status
  2. Find the specified node (or all new nodes with --all)
  3. Install RKE2 on the node(s)
  4. Join node(s) to the cluster
  5. Configure node labels and roles

Prerequisites:
  - Cluster must already exist (run 'roi up' first)
  - Node must be defined in cluster.yaml with appropriate roles
  - SSH access to the node must be configured

Examples:
  # Add a single node (reads config from cluster.yaml)
  roi add node worker-2

  # Add all new nodes from cluster.yaml
  roi add node --all

  # Add node without confirmation
  roi add node worker-2 --skip-confirm

  # Add all nodes without confirmation
  roi add node --all --skip-confirm

  # Use custom config file
  roi add node worker-2 -c my-cluster.yaml`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var nodeName string
			if len(args) > 0 {
				nodeName = args[0]
			}
			return runAddNode(configFile, nodeName, all, skipConfirm)
		},
	}

	cmd.Flags().StringVarP(&configFile, "config", "c", "cluster.yaml", "Path to cluster configuration file")
	cmd.Flags().BoolVar(&all, "all", false, "Add all new nodes from config file")
	cmd.Flags().BoolVar(&skipConfirm, "skip-confirm", false, "Skip confirmation prompt")

	return cmd
}

func runAddNode(configFile, nodeName string, all, skipConfirm bool) error {
	// Validate arguments
	if nodeName == "" && !all {
		return fmt.Errorf("please specify a node name or use --all to add all new nodes")
	}
	if nodeName != "" && all {
		return fmt.Errorf("cannot specify both node name and --all flag")
	}

	logger.Log.Info("=== Adding Node(s) to Cluster ===")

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

	// 5. Execute add nodes (single or all)
	if all {
		// Add all new nodes
		if err := addnode.AddAllNodes(clusterScope, skipConfirm); err != nil {
			return fmt.Errorf("failed to add nodes: %w", err)
		}
	} else {
		// Add single node
		if err := addnode.AddSingleNode(clusterScope, nodeName, skipConfirm); err != nil {
			return fmt.Errorf("failed to add node: %w", err)
		}
	}

	logger.Log.Success("✓ Node(s) added successfully")

	return nil
}
