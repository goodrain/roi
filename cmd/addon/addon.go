package addon

import (
	"github.com/spf13/cobra"
)

// NewAddonCmd creates the 'roi addon' command
func NewAddonCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "addon",
		Short: "Manage Rainbond addons",
		Long: `Manage optional Rainbond addons and extensions.

Available addons:
  sourcebuild    Enable offline CNB source build support

Examples:
  # Install offline CNB source build assets
  roi addon sourcebuild

  # Install with custom config
  roi addon sourcebuild -f cluster.yaml`,
	}

	// Add subcommands
	cmd.AddCommand(NewSourceBuildCmd())

	return cmd
}
