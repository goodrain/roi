package logger

import (
	"strings"
	"testing"
)

func TestEventReporterEmitsHeaderAndChangedLines(t *testing.T) {
	t.Parallel()

	var outputs []string
	reporter := NewEventReporter("[InstallRainbond] Install Rainbond platform", func(msg string) {
		outputs = append(outputs, msg)
	})

	reporter.Update("operator", []string{
		"message: [rbd-system] waiting for rainbond-operator: 0/1 replicas ready",
	})
	reporter.Update("operator", []string{
		"message: [rbd-system] waiting for rainbond-operator: 0/1 replicas ready",
	})
	reporter.Update("deployment", []string{
		"message: [rbd-system] waiting for Rainbond pods (1/3 ready): rbd-api(CrashLoopBackOff), rbd-gateway(Pending)",
	})
	reporter.Success("success: [rbd-system] Rainbond deployment is ready")

	joined := strings.Join(outputs, "\n")
	for _, want := range []string{
		"[InstallRainbond] Install Rainbond platform",
		"message: [rbd-system] waiting for rainbond-operator: 0/1 replicas ready",
		"message: [rbd-system] waiting for Rainbond pods (1/3 ready): rbd-api(CrashLoopBackOff), rbd-gateway(Pending)",
		"success: [rbd-system] Rainbond deployment is ready",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got output=%q, want substring %q", joined, want)
		}
	}

	if strings.Count(joined, "[InstallRainbond] Install Rainbond platform") != 1 {
		t.Fatalf("got output=%q, want header only once", joined)
	}
	if strings.Count(joined, "waiting for rainbond-operator") != 1 {
		t.Fatalf("got output=%q, want unchanged line only once", joined)
	}
}
