package addnode

import (
	"strings"
	"testing"
)

func TestRenderAddNodeSummary(t *testing.T) {
	t.Parallel()

	out := renderAddNodeSummary("Add node summary", []NodeSummary{
		{Name: "worker2", Status: "success"},
		{Name: "worker3", Status: "failed", Stage: "wait node ready"},
		{Name: "worker4", Status: "skipped"},
	})

	for _, want := range []string{
		"Add node summary:",
		"- worker2: success",
		"- worker3: failed (wait node ready)",
		"- worker4: skipped",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("got output=%q, want substring %q", out, want)
		}
	}
}
