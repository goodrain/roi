package mysql

import (
	"strings"
	"testing"
)

func TestRenderMySQLWaitLinesShowsBlockingPods(t *testing.T) {
	t.Parallel()

	lines := renderMySQLWaitLines(&DeploymentStatus{
		Namespace:    "rbd-system",
		Ready:        false,
		ReadyPods:    1,
		ExpectedPods: 2,
		Pods: []PodStatus{
			{Name: "mysql-primary-0", Ready: true, Status: "Running", Reason: "Running"},
			{Name: "mysql-secondary-0", Ready: false, Status: "Pending", Reason: "Pending"},
		},
	})

	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		"message: [rbd-system] waiting for MySQL pods (1/2 ready): mysql-secondary-0(Pending)",
		"message: [rbd-system] blocking states: Pending(1)",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got lines=%q, want substring %q", joined, want)
		}
	}
}
