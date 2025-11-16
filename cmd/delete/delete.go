package delete

import (
	"github.com/spf13/cobra"
)

// NewDeleteCmd creates the delete command
func NewDeleteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete resources (nodes, cluster, applications)",
		Long: `Delete resources from the cluster.

Available subcommands:
  node      - Delete a node from the cluster
  rainbond  - Completely uninstall Rainbond application and all data
  cluster   - Delete the entire cluster`,
	}

	cmd.AddCommand(newDeleteNodeCmd())
	cmd.AddCommand(newDeleteRainbondCmd())
	cmd.AddCommand(newDeleteClusterCmd())

	return cmd
}
