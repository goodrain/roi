package diagnostics

import (
	"fmt"
	"strings"
	"unicode"
)

type StepProgressReporter struct {
	ctx          Context
	report       func(string)
	currentStage Stage
	currentLines []string
	hasHeader    bool
}

func NewStepProgressReporter(ctx Context, report func(string)) *StepProgressReporter {
	if report == nil {
		report = func(string) {}
	}

	return &StepProgressReporter{
		ctx:    ctx,
		report: report,
	}
}

func (r *StepProgressReporter) Advance(stage Stage, snap ProbeSnapshot) {
	lines := renderStepLines(r.ctx, stage, snap)

	if !r.hasHeader {
		r.report("  " + formatModuleHeader(r.ctx))
		r.hasHeader = true
	}

	if r.currentStage != stage {
		r.currentStage = stage
		r.currentLines = nil
	}

	for i, line := range lines {
		if i >= len(r.currentLines) || r.currentLines[i] != line {
			r.report("  " + line)
		}
	}

	r.currentLines = lines
}

func (r *StepProgressReporter) Success(message string) {
	if !r.hasHeader {
		r.report("  " + formatModuleHeader(r.ctx))
		r.hasHeader = true
	}
	r.report(fmt.Sprintf("  success: [%s] %s", formatHost(r.ctx), message))
	r.currentStage = ""
	r.currentLines = nil
}

func (r *StepProgressReporter) Finish() {
	r.currentStage = ""
	r.currentLines = nil
}

func renderStepLines(ctx Context, stage Stage, snap ProbeSnapshot) []string {
	var lines []string

	switch stage {
	case StageWaitServiceActive:
		lines = append(lines, fmt.Sprintf(
			"message: [%s] waiting for rke2-server startup: service %s, kubeconfig %s, supervisor port :9345 %s",
			formatHost(ctx),
			boolLabel(snap.ServiceActive, "active", "inactive"),
			boolLabel(snap.KubeconfigExists, "exists", "missing"),
			boolLabel(snap.Port9345Listening, "up", "down"),
		))
	case StageWaitAPIReady:
		lines = append(lines, fmt.Sprintf(
			"message: [%s] waiting for Kubernetes API: port :6443 %s, kubectl %s",
			formatHost(ctx),
			boolLabel(snap.Port6443Listening, "up", "down"),
			boolLabel(snap.KubectlOK, "ok", "failed"),
		))
	case StageWaitKubeSystemPods:
		lines = append(lines, renderKubeSystemLines(ctx, snap)...)
	case StageWaitClusterReady:
		lines = append(lines, renderClusterReadyLines(ctx, snap)...)
	case StageWaitNodeRegistered:
		lines = append(lines, fmt.Sprintf(
			"message: [%s] waiting for node registration: service %s, node registration %s",
			formatHost(ctx),
			boolLabel(snap.ServiceActive, "active", "inactive"),
			boolLabel(snap.NodeRegistered, "done", "pending"),
		))
	case StageWaitNodeReady:
		lines = append(lines, fmt.Sprintf(
			"message: [%s] waiting for node readiness: service %s, node registered %s, node ready %s",
			formatHost(ctx),
			boolLabel(snap.ServiceActive, "active", "inactive"),
			boolLabel(snap.NodeRegistered, "yes", "no"),
			boolLabel(snap.NodeReady, "yes", "no"),
		))
	default:
		lines = append(lines, fmt.Sprintf(
			"message: [%s] waiting for %s: service %s",
			formatHost(ctx),
			stage.DisplayName(),
			boolLabel(snap.ServiceActive, "active", "inactive"),
		))
	}

	if line := latestRelevantLine(snap); line != "" {
		lines = append(lines, "stdout: ["+formatHost(ctx)+"] "+truncateLine(line, 180))
	}

	return lines
}

func renderKubeSystemLines(ctx Context, snap ProbeSnapshot) []string {
	host := formatHost(ctx)
	if snap.KubeSystemTotalPods == 0 {
		return []string{
			fmt.Sprintf("message: [%s] waiting for kube-system pods to appear", host),
		}
	}

	lines := []string{
		fmt.Sprintf(
			"message: [%s] waiting for kube-system pods (%d/%d ready): %s",
			host,
			snap.KubeSystemReadyPods,
			snap.KubeSystemTotalPods,
			podSummary(snap.NotReadyPods),
		),
	}
	if len(snap.ReasonCounts) > 0 {
		lines = append(lines, fmt.Sprintf("message: [%s] blocking states: %s", host, formatReasonCounts(snap.ReasonCounts)))
	}
	return lines
}

func renderClusterReadyLines(ctx Context, snap ProbeSnapshot) []string {
	host := formatHost(ctx)
	expected := snap.ExpectedNodes
	if expected == 0 {
		expected = max(snap.RegisteredCount, snap.ReadyCount)
	}

	lines := []string{
		fmt.Sprintf(
			"message: [%s] waiting for cluster readiness: registered %d/%d, ready %d/%d, waiting nodes %s",
			host,
			snap.RegisteredCount,
			expected,
			snap.ReadyCount,
			expected,
			stringSummary(snap.NotReadyNodes),
		),
	}
	if snap.KubeSystemTotalPods > 0 {
		if len(snap.NotReadyPods) > 0 {
			lines = append(lines, fmt.Sprintf(
				"message: [%s] kube-system pods %d/%d ready: %s",
				host,
				snap.KubeSystemReadyPods,
				snap.KubeSystemTotalPods,
				podSummary(snap.NotReadyPods),
			))
		} else {
			lines = append(lines, fmt.Sprintf(
				"message: [%s] kube-system pods %d/%d ready",
				host,
				snap.KubeSystemReadyPods,
				snap.KubeSystemTotalPods,
			))
		}
	}
	if len(snap.ReasonCounts) > 0 {
		lines = append(lines, fmt.Sprintf("message: [%s] blocking states: %s", host, formatReasonCounts(snap.ReasonCounts)))
	}
	return lines
}

func podSummary(pods []PodStatus) string {
	if len(pods) == 0 {
		return "none"
	}

	names := make([]string, 0, len(pods))
	for i, pod := range pods {
		if i >= 5 {
			break
		}
		names = append(names, fmt.Sprintf("%s(%s)", pod.Name, podStatusLabel(pod)))
	}
	if extra := len(pods) - len(names); extra > 0 {
		names = append(names, fmt.Sprintf("+%d more", extra))
	}
	return strings.Join(names, ", ")
}

func stringSummary(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return strings.Join(values, ", ")
}

func podStatusLabel(pod PodStatus) string {
	if pod.Reason != "" {
		return pod.Reason
	}
	if pod.Status != "" {
		return pod.Status
	}
	return "unknown"
}

func formatModuleHeader(ctx Context) string {
	step := ctx.StepName()
	return fmt.Sprintf("[%s] %s", moduleName(step), step)
}

func moduleName(step string) string {
	var out strings.Builder
	var word []rune

	flush := func() {
		if len(word) == 0 {
			return
		}
		out.WriteRune(unicode.ToUpper(word[0]))
		for _, r := range word[1:] {
			out.WriteRune(r)
		}
		word = word[:0]
	}

	for _, r := range step {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			word = append(word, r)
			continue
		}
		flush()
	}
	flush()

	if out.Len() == 0 {
		return "RKE2"
	}
	return out.String()
}

func formatHost(ctx Context) string {
	if strings.TrimSpace(ctx.Host) != "" {
		return ctx.Host
	}
	return "unknown"
}

func latestRelevantLine(snap ProbeSnapshot) string {
	if line := latestPriorityLine(snap.JournalHighlights); line != "" {
		return line
	}
	for i := len(snap.JournalHighlights) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(snap.JournalHighlights[i]); line != "" {
			return line
		}
	}
	if line := latestPriorityLine(snap.ServiceStatusLines); line != "" {
		return line
	}
	for i := len(snap.ServiceStatusLines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(snap.ServiceStatusLines[i]); line != "" {
			return line
		}
	}
	return ""
}

func latestPriorityLine(lines []string) string {
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if isPriorityLogLine(line) {
			return line
		}
	}
	return ""
}

func isPriorityLogLine(line string) bool {
	lower := strings.ToLower(line)
	return strings.Contains(lower, "remotedialer proxy error") ||
		strings.Contains(lower, "failed to connect to proxy") ||
		strings.Contains(lower, "/v1-rke2/connect") ||
		strings.Contains(lower, ":9345")
}

func truncateLine(line string, limit int) string {
	if limit <= 0 || len(line) <= limit {
		return line
	}
	if limit <= 3 {
		return line[:limit]
	}
	return line[:limit-3] + "..."
}
