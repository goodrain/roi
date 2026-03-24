package diagnostics

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

func BuildDetailCommands(ctx Context, serviceName string) []string {
	target := ctx.Address
	if target == "" {
		target = ctx.Host
	}
	user := ctx.User
	if user == "" {
		user = "root"
	}

	commands := []string{
		fmt.Sprintf("systemctl status %s --no-pager -l", serviceName),
		fmt.Sprintf("journalctl -u %s -n 200 --no-pager", serviceName),
		fmt.Sprintf("journalctl -u %s -f", serviceName),
	}

	if isLocalTarget(target) {
		return commands
	}

	out := make([]string, 0, len(commands))
	for _, cmd := range commands {
		out = append(out, fmt.Sprintf(`ssh %s@%s "%s"`, user, target, cmd))
	}
	return out
}

func RenderProgress(ctx Context, stage Stage, snap ProbeSnapshot, elapsed time.Duration) string {
	var b strings.Builder

	writeLine(&b, "Host: %s", ctx.Host)
	writeLine(&b, "Stage: %s", stage.DisplayName())
	writeLine(&b, "Progress:")

	switch stage {
	case StageWaitKubeSystemPods:
		writeLine(&b, "- kube-system pods: %d/%d ready", snap.KubeSystemReadyPods, snap.KubeSystemTotalPods)
		if len(snap.NotReadyPods) > 0 {
			names := make([]string, 0, len(snap.NotReadyPods))
			for i, pod := range snap.NotReadyPods {
				if i >= 5 {
					break
				}
				names = append(names, pod.Name)
			}
			writeLine(&b, "- not ready: %s", strings.Join(names, ", "))
		}
		if len(snap.ReasonCounts) > 0 {
			writeLine(&b, "- waiting reason: %s", formatReasonCounts(snap.ReasonCounts))
		}
	case StageWaitClusterReady:
		expected := snap.ExpectedNodes
		if expected == 0 {
			expected = max(snap.RegisteredCount, snap.ReadyCount)
		}
		writeLine(&b, "- expected=%d, registered=%d, ready=%d", expected, snap.RegisteredCount, snap.ReadyCount)
		if len(snap.NotReadyNodes) > 0 {
			writeLine(&b, "- not ready nodes: %s", strings.Join(snap.NotReadyNodes, ", "))
		}
		if snap.KubeSystemTotalPods > 0 {
			writeLine(&b, "- kube-system pods: %d/%d ready", snap.KubeSystemReadyPods, snap.KubeSystemTotalPods)
			if len(snap.ReasonCounts) > 0 {
				writeLine(&b, "- waiting reason: %s", formatReasonCounts(snap.ReasonCounts))
			}
		}
	case StageWaitNodeRegistered, StageWaitNodeReady:
		writeLine(&b, "- systemd_service=%s", boolLabel(snap.ServiceActive, "active", "inactive"))
		writeLine(&b, "- node_registered=%s", boolLabel(snap.NodeRegistered, "yes", "no"))
		writeLine(&b, "- node_ready=%s", boolLabel(snap.NodeReady, "yes", "no"))
	default:
		writeLine(&b, "- install_script=done")
		writeLine(&b, "- systemd_service=%s", boolLabel(snap.ServiceActive, "active", "inactive"))
		writeLine(&b, "- kubeconfig=%s", boolLabel(snap.KubeconfigExists, "exists", "missing"))
		writeLine(&b, "- port_9345=%s", boolLabel(snap.Port9345Listening, "listening", "not_listening"))
		writeLine(&b, "- port_6443=%s", boolLabel(snap.Port6443Listening, "listening", "not_listening"))
		writeLine(&b, "- kubectl=%s", boolLabel(snap.KubectlOK, "ok", "failed"))
	}

	writeLine(&b, "Elapsed: %s", elapsed.Truncate(time.Second))
	return strings.TrimRight(b.String(), "\n")
}

func RenderFailureSummary(ctx Context, diag *Diagnosis) string {
	if diag == nil {
		return ""
	}

	var b strings.Builder
	host := formatHost(ctx)
	writeLine(&b, "failed: [%s] %s timed out", host, ctx.StepName())
	writeLine(&b, "message: [%s] stage: %s", host, diag.Stage.DisplayName())

	if len(diag.EvidenceLines) > 0 {
		for _, line := range diag.EvidenceLines {
			writeLine(&b, "message: [%s] evidence: %s", host, line)
		}
	}

	if len(diag.PossibleCauses) > 0 {
		for _, cause := range diag.PossibleCauses {
			writeLine(&b, "message: [%s] possible cause: %s", host, cause)
		}
	}

	if len(diag.WhatToCheck) > 0 {
		for _, item := range diag.WhatToCheck {
			writeLine(&b, "message: [%s] check: %s", host, item)
		}
	}

	if len(diag.DetailCommands) > 0 {
		for _, cmd := range diag.DetailCommands {
			writeLine(&b, "command: [%s] %s", host, cmd)
		}
	}

	return strings.TrimRight(b.String(), "\n")
}

func boolLabel(value bool, yes, no string) string {
	if value {
		return yes
	}
	return no
}

func formatReasonCounts(reasonCounts map[string]int) string {
	keys := make([]string, 0, len(reasonCounts))
	for key := range reasonCounts {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s(%d)", key, reasonCounts[key]))
	}
	return strings.Join(parts, ", ")
}

func isLocalTarget(target string) bool {
	return target == "" || target == "127.0.0.1" || target == "localhost" || target == "::1"
}

func writeLine(b *strings.Builder, format string, args ...interface{}) {
	fmt.Fprintf(b, format+"\n", args...)
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
