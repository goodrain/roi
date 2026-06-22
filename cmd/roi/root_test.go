package roi

import (
	"testing"

	"github.com/spf13/cobra"
)

func TestNewRootCommandDoesNotRegisterLegacyAddCommand(t *testing.T) {
	rootCmd := NewRootCommand()

	if got := findSubcommand(rootCmd, "add"); got != nil {
		t.Fatalf("unexpected legacy add command registered: %q", got.Name())
	}
}

func TestNewRootCommandDeleteCommandDoesNotRegisterNodeSubcommand(t *testing.T) {
	rootCmd := NewRootCommand()

	deleteCmd := findSubcommand(rootCmd, "delete")
	if deleteCmd == nil {
		t.Fatal("delete command not registered")
	}

	if got := findSubcommand(deleteCmd, "node"); got != nil {
		t.Fatalf("unexpected legacy delete node command registered: %q", got.Name())
	}
	if got := findSubcommand(deleteCmd, "cluster"); got == nil {
		t.Fatal("delete cluster command not registered")
	}
	if got := findSubcommand(deleteCmd, "rainbond"); got == nil {
		t.Fatal("delete rainbond command not registered")
	}
}

func TestNewRootCommandSilencesCobraErrorPrinting(t *testing.T) {
	rootCmd := NewRootCommand()

	if !rootCmd.SilenceErrors {
		t.Fatal("root command should let Main print returned errors exactly once")
	}
}

func findSubcommand(cmd *cobra.Command, name string) *cobra.Command {
	for _, child := range cmd.Commands() {
		if child.Name() == name {
			return child
		}
	}
	return nil
}
