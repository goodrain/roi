package diagnostics

import (
	"fmt"
	"strings"
)

type StepProgressReporter struct {
	ctx          Context
	report       func(string)
	currentStage Stage
	currentLines []string
	hasStage     bool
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
	header, lines := renderStepBlock(stage, snap)

	if !r.hasStage || r.currentStage != stage {
		if r.hasStage {
			r.report("  done")
			r.report("")
		}

		r.report(fmt.Sprintf("  [%s]", header))
		r.currentStage = stage
		r.currentLines = nil
		r.hasStage = true
	}

	for i, line := range lines {
		if i >= len(r.currentLines) || r.currentLines[i] != line {
			r.report("  " + line)
		}
	}

	r.currentLines = lines
}

func (r *StepProgressReporter) Finish() {
	if !r.hasStage {
		return
	}

	r.report("  done")
	r.report("")
	r.currentStage = ""
	r.currentLines = nil
	r.hasStage = false
}

func renderStepBlock(stage Stage, snap ProbeSnapshot) (string, []string) {
	switch stage {
	case StageWaitServiceActive:
		return "systemd starting 1/4", []string{
			fmt.Sprintf("service=%s", boolLabel(snap.ServiceActive, "active", "inactive")),
			fmt.Sprintf("kubeconfig=%s", boolLabel(snap.KubeconfigExists, "exists", "missing")),
			fmt.Sprintf(":9345=%s", boolLabel(snap.Port9345Listening, "up", "down")),
		}
	case StageWaitAPIReady:
		return "api ready 2/4", []string{
			fmt.Sprintf(":6443=%s", boolLabel(snap.Port6443Listening, "up", "down")),
			fmt.Sprintf("kubectl=%s", boolLabel(snap.KubectlOK, "ok", "failed")),
		}
	case StageWaitKubeSystemPods:
		return "kube-system ready 3/4", []string{
			fmt.Sprintf("ready=%d/%d", snap.KubeSystemReadyPods, snap.KubeSystemTotalPods),
			fmt.Sprintf("reasons=%s", reasonSummary(snap.ReasonCounts)),
			fmt.Sprintf("not_ready=%s", podSummary(snap.NotReadyPods)),
		}
	case StageWaitClusterReady:
		expected := snap.ExpectedNodes
		if expected == 0 {
			expected = max(snap.RegisteredCount, snap.ReadyCount)
		}
		return "cluster ready 1/1", []string{
			fmt.Sprintf("registered=%d/%d", snap.RegisteredCount, expected),
			fmt.Sprintf("ready=%d/%d", snap.ReadyCount, expected),
			fmt.Sprintf("not_ready_nodes=%s", stringSummary(snap.NotReadyNodes)),
			fmt.Sprintf("kube-system=%d/%d", snap.KubeSystemReadyPods, snap.KubeSystemTotalPods),
			fmt.Sprintf("reasons=%s", reasonSummary(snap.ReasonCounts)),
		}
	case StageWaitNodeRegistered:
		return "node registered 1/2", []string{
			fmt.Sprintf("service=%s", boolLabel(snap.ServiceActive, "active", "inactive")),
			fmt.Sprintf("node_registered=%s", boolLabel(snap.NodeRegistered, "yes", "no")),
		}
	case StageWaitNodeReady:
		return "node ready 2/2", []string{
			fmt.Sprintf("service=%s", boolLabel(snap.ServiceActive, "active", "inactive")),
			fmt.Sprintf("node_ready=%s", boolLabel(snap.NodeReady, "yes", "no")),
		}
	default:
		return stage.DisplayName(), []string{
			fmt.Sprintf("service=%s", boolLabel(snap.ServiceActive, "active", "inactive")),
		}
	}
}

func reasonSummary(reasonCounts map[string]int) string {
	if len(reasonCounts) == 0 {
		return "none"
	}
	return formatReasonCounts(reasonCounts)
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
		names = append(names, pod.Name)
	}
	return strings.Join(names, ",")
}

func stringSummary(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return strings.Join(values, ",")
}
