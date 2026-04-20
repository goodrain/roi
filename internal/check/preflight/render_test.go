package preflight

import (
	"strings"
	"testing"
)

func TestRenderReportLinesIncludesSummaryAndFindings(t *testing.T) {
	t.Parallel()

	report := NewReport()
	report.AddRemediableBlocker("host.swap.enabled", "node1", "swap is enabled and must be disabled before installation")
	report.AddWarning("host.firewall.active", "node1", "firewall is active")
	report.AddAutoRemediated("host.swap.enabled", "node1", "swap is enabled and must be disabled before installation")
	report.AddVerificationFailure("verify.limits.missing", "node1", "limits configuration is still missing after remediation")

	lines := renderReportLines(report)

	var flat []string
	for _, line := range lines {
		flat = append(flat, line.text)
	}
	joined := strings.Join(flat, "\n")

	for _, want := range []string{
		"message: [prepare] Summary: 0 blockers, 1 remediable blockers, 1 warnings, 1 auto-remediated, 1 verification failures",
		"warning: [node1] firewall is active",
		"message: [node1] auto-remediated: swap was enabled and has been disabled",
		"error: [node1] limits configuration is still missing after remediation",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("renderReportLines() = %q, want substring %q", joined, want)
		}
	}

	if strings.Contains(joined, "message: [node1] swap is enabled and must be disabled before installation") {
		t.Fatalf("renderReportLines() should not show raw auto-remediated blocker message, got %q", joined)
	}
}
