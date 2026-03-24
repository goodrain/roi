package rainbond

import (
	"strings"
	"testing"
)

func TestRenderOperatorWaitLines(t *testing.T) {
	t.Parallel()

	lines := renderOperatorWaitLines("rbd-system", 0, 1)
	joined := strings.Join(lines, "\n")

	want := "message: [rbd-system] waiting for rainbond-operator: 0/1 replicas ready"
	if !strings.Contains(joined, want) {
		t.Fatalf("got lines=%q, want substring %q", joined, want)
	}
}

func TestRenderDeploymentWaitLinesShowsBlockingPods(t *testing.T) {
	t.Parallel()

	lines := renderDeploymentWaitLines(&DeploymentStatus{
		Namespace: "rbd-system",
		Pods: []PodStatus{
			{Name: "rbd-api-abc", Ready: false, Status: "Running", Reason: "CrashLoopBackOff"},
			{Name: "rbd-gateway-abc", Ready: false, Status: "Pending", Reason: "Pending"},
			{Name: "rbd-worker-abc", Ready: true, Status: "Running", Reason: "Running"},
		},
	})

	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		"message: [rbd-system] waiting for Rainbond pods (1/3 ready): rbd-api-abc(CrashLoopBackOff), rbd-gateway-abc(Pending)",
		"message: [rbd-system] blocking states: CrashLoopBackOff(1), Pending(1)",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got lines=%q, want substring %q", joined, want)
		}
	}
}
