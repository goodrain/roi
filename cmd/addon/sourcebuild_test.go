package addon

import (
	"strings"
	"testing"
)

func TestSourceBuildRejectsArchWithMultiArch(t *testing.T) {
	cmd := NewSourceBuildCmd()
	cmd.SetArgs([]string{"--arch", "amd64", "--multiarch"})

	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("Execute() error = %v, want --arch/--multiarch conflict", err)
	}
}
