package delete

import (
	"github.com/spf13/cobra"
)

// NewDeleteCmd creates the delete command
func NewDeleteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete resources (cluster, rainbond)",
		Long:  "Delete cluster-wide resources.",
	}

	cmd.AddCommand(newDeleteRainbondCmd())
	cmd.AddCommand(newDeleteClusterCmd())

	return cmd
}
