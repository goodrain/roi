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

func TestLocalExecutionPrivilegePolicy(t *testing.T) {
	for _, tc := range []struct {
		path         []string
		requiresRoot bool
	}{
		{[]string{"up"}, true},
		{[]string{"delete", "cluster"}, true},
		{[]string{"delete", "rainbond"}, true},
		{[]string{"addon", "sourcebuild"}, true},
		{[]string{"download"}, false},
		{[]string{"version"}, false},
		{[]string{"recover-config"}, false},
	} {
		t.Run(tc.path[len(tc.path)-1], func(t *testing.T) {
			command := NewRootCommand()
			for _, name := range tc.path {
				command = findSubcommand(command, name)
				if command == nil {
					t.Fatalf("missing command %s", name)
				}
			}
			if err := validateLocalExecution(command, 1000); (err != nil) != tc.requiresRoot {
				t.Fatalf("unexpected privilege check: %v", err)
			}
			if err := validateLocalExecution(command, 0); err != nil {
				t.Fatal(err)
			}
		})
	}
}
