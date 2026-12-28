package preflight

import "fmt"

type logLine struct {
	level string
	text  string
}

// RenderedLogLine is an exported log line used by callers outside the package.
type RenderedLogLine struct {
	Level string
	Text  string
}

func renderReportLines(report *Report) []logLine {
	if report == nil {
		return nil
	}

	lines := []logLine{
		{
			level: "message",
			text: fmt.Sprintf(
				"message: [prepare] Summary: %d blockers, %d remediable blockers, %d warnings, %d auto-remediated, %d verification failures",
				len(report.Blockers),
				len(report.RemediableBlockers),
				len(report.Warnings),
				len(report.AutoRemediated),
				len(report.VerificationFailures),
			),
		},
	}

	for _, finding := range report.Blockers {
		lines = append(lines, logLine{level: "error", text: formatFinding("error", finding)})
	}
	for _, finding := range report.RemediableBlockers {
		lines = append(lines, logLine{level: "error", text: formatFinding("error", finding)})
	}
	for _, finding := range report.Warnings {
		lines = append(lines, logLine{level: "warning", text: formatFinding("warning", finding)})
	}
	for _, finding := range report.AutoRemediated {
		lines = append(lines, logLine{level: "message", text: formatAutoRemediatedFinding(finding)})
	}
	for _, finding := range report.VerificationFailures {
		lines = append(lines, logLine{level: "error", text: formatFinding("error", finding)})
	}
	for _, finding := range report.Infos {
		lines = append(lines, logLine{level: "message", text: formatFinding("message", finding)})
	}

	return lines
}

func formatFinding(level string, finding Finding) string {
	host := finding.Host
	if host == "" {
		host = "prepare"
	}
	return fmt.Sprintf("%s: [%s] %s", level, host, finding.Message)
}

func formatAutoRemediatedFinding(finding Finding) string {
	host := finding.Host
	if host == "" {
		host = "prepare"
	}
	return fmt.Sprintf("message: [%s] auto-remediated: %s", host, autoRemediatedMessage(finding))
}

func autoRemediatedMessage(finding Finding) string {
	switch finding.Code {
	case "host.swap.enabled":
		return "swap was enabled and has been disabled"
	case "host.firewalld.active":
		return "firewalld was active and has been disabled"
	case "host.ufw.active":
		return "ufw was active and has been disabled"
	case "host.selinux.enforcing":
		return "SELinux was Enforcing and has been adjusted"
	case "host.sysctl.missing":
		return "system sysctl configuration was missing and has been configured"
	case "host.modules.missing":
		return "kernel module autoload configuration was missing and has been configured"
	case "host.limits.missing":
		return "system limits configuration was missing and has been configured"
	case "host.networkmanager.rke2_canal.missing":
		return "NetworkManager RKE2 canal configuration was missing and has been configured"
	case "host.networkmanager.nm_cloud_setup.enabled":
		return "NetworkManager nm-cloud-setup units were enabled or active and have been disabled"
	case "host.apparmor.unprivileged_unconfined.restricted":
		return "kernel.apparmor_restrict_unprivileged_unconfined was enabled (1) and has been set to 0 and persisted in /etc/sysctl.d/99-rainbond-apparmor.conf"
	default:
		if finding.Code != "" {
			return fmt.Sprintf("resolved finding %s", finding.Code)
		}
		return "resolved finding"
	}
}

// RenderLogLines renders report lines for external callers.
func RenderLogLines(report *Report) []RenderedLogLine {
	lines := renderReportLines(report)
	rendered := make([]RenderedLogLine, 0, len(lines))
	for _, line := range lines {
		rendered = append(rendered, RenderedLogLine{
			Level: line.level,
			Text:  line.text,
		})
	}
	return rendered
}

// SummarizeBlockingIssues renders a short error-safe summary for callers that
// need to return an error after the detailed report has already been logged.
func SummarizeBlockingIssues(report *Report) string {
	findings := blockingFindings(report)
	count := len(findings)
	if count == 0 {
		return "no blocking issues"
	}

	first := findings[0]
	host := first.Host
	if host == "" {
		host = "prepare"
	}

	word := "issues"
	if count == 1 {
		word = "issue"
	}
	return fmt.Sprintf("%d blocking %s; first: [%s] %s", count, word, host, first.Message)
}

func blockingFindings(report *Report) []Finding {
	if report == nil {
		return nil
	}

	findings := make([]Finding, 0, len(report.Blockers)+len(report.RemediableBlockers)+len(report.VerificationFailures))
	findings = append(findings, report.Blockers...)
	findings = append(findings, report.RemediableBlockers...)
	findings = append(findings, report.VerificationFailures...)
	return findings
}
