package add

import "github.com/spf13/cobra"

// NewAddCmd creates the add command
func NewAddCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add node to the cluster",
		Long:  "Add node resources to an existing cluster.",
	}

	cmd.AddCommand(newAddNodeCmd())

	return cmd
}
