package add

import "github.com/spf13/cobra"

// NewAddCmd creates the add command
func NewAddCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add resources to the cluster",
		Long: `Add resources to an existing cluster.

Available subcommands:
  node - Add nodes to the cluster`,
	}

	cmd.AddCommand(newAddNodeCmd())

	return cmd
}
