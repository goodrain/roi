package preflight

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

func confirmDiskIOWarnings(warnings []Finding) error {
	return promptDiskIOWarnings(warnings, os.Stdin, os.Stdout, term.IsTerminal(int(os.Stdin.Fd())))
}

func promptDiskIOWarnings(warnings []Finding, input io.Reader, output io.Writer, interactive bool) error {
	if !interactive {
		return fmt.Errorf("disk IO warnings require manual confirmation in an interactive terminal; installation cancelled")
	}
	for _, warning := range warnings {
		if _, err := fmt.Fprintf(output, "WARNING: [%s] %s\n", warning.Host, warning.Message); err != nil {
			return fmt.Errorf("display disk IO warning: %w", err)
		}
	}
	if _, err := fmt.Fprint(output, "These disks may reduce etcd performance. Continue despite the disk IO warnings? [y/N]: "); err != nil {
		return fmt.Errorf("display disk IO confirmation: %w", err)
	}
	answer, err := bufio.NewReader(input).ReadString('\n')
	if err != nil {
		return fmt.Errorf("disk IO warnings were not confirmed; installation cancelled: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return nil
	default:
		return fmt.Errorf("disk IO warnings were not confirmed; installation cancelled")
	}
}
