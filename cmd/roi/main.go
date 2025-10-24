package roi

import (
	"fmt"
	"os"
)

// Main is the entry point for the ROI CLI
func Main() {
	rootCmd := NewRootCommand()

	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
