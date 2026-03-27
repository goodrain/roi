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
		lines = append(lines, logLine{level: "message", text: formatFinding("message", finding)})
	}
	for _, finding := range report.VerificationFailures {
		lines = append(lines, logLine{level: "error", text: formatFinding("error", finding)})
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
