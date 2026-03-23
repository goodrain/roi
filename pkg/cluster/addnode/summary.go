package addnode

import (
	"fmt"
	"strings"
)

type NodeSummary struct {
	Name   string
	Status string
	Stage  string
}

func renderAddNodeSummary(title string, summaries []NodeSummary) string {
	var b strings.Builder
	b.WriteString(title)
	b.WriteString(":\n")

	for _, summary := range summaries {
		if summary.Stage != "" {
			fmt.Fprintf(&b, "- %s: %s (%s)\n", summary.Name, summary.Status, summary.Stage)
			continue
		}
		fmt.Fprintf(&b, "- %s: %s\n", summary.Name, summary.Status)
	}

	return strings.TrimRight(b.String(), "\n")
}
