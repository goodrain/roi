package delete

import (
	"github.com/spf13/cobra"
)

// NewDeleteCmd creates the delete command
func NewDeleteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete resources (nodes, cluster, rainbond)",
		Long:  "Delete resources from the cluster.",
	}

	cmd.AddCommand(newDeleteNodeCmd())
	cmd.AddCommand(newDeleteRainbondCmd())
	cmd.AddCommand(newDeleteClusterCmd())

	return cmd
}
