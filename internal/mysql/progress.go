package mysql

import (
	"fmt"
	"sort"
	"strings"
)

func renderMySQLWaitLines(status *DeploymentStatus) []string {
	if status == nil {
		return nil
	}

	if status.ExpectedPods == 0 {
		return []string{
			fmt.Sprintf("message: [%s] waiting for MySQL pods to appear", status.Namespace),
		}
	}

	lines := []string{
		fmt.Sprintf(
			"message: [%s] waiting for MySQL pods (%d/%d ready): %s",
			status.Namespace,
			status.ReadyPods,
			status.ExpectedPods,
			summarizeMySQLBlockingPods(status.Pods),
		),
	}

	if blockingStates := summarizeMySQLBlockingStates(status.Pods); blockingStates != "" {
		lines = append(lines, fmt.Sprintf("message: [%s] blocking states: %s", status.Namespace, blockingStates))
	}

	return lines
}

func summarizeMySQLBlockingPods(pods []PodStatus) string {
	blocking := make([]string, 0, len(pods))
	totalBlocking := 0
	for _, pod := range pods {
		if pod.Ready {
			continue
		}
		totalBlocking++
		if len(blocking) < 5 {
			blocking = append(blocking, fmt.Sprintf("%s(%s)", pod.Name, mysqlPodReasonLabel(pod)))
		}
	}
	if len(blocking) == 0 {
		return "none"
	}
	if extra := totalBlocking - len(blocking); extra > 0 {
		blocking = append(blocking, fmt.Sprintf("+%d more", extra))
	}
	return strings.Join(blocking, ", ")
}

func summarizeMySQLBlockingStates(pods []PodStatus) string {
	counts := make(map[string]int)
	for _, pod := range pods {
		if pod.Ready {
			continue
		}
		counts[mysqlPodReasonLabel(pod)]++
	}
	if len(counts) == 0 {
		return ""
	}

	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s(%d)", key, counts[key]))
	}
	return strings.Join(parts, ", ")
}

func mysqlPodReasonLabel(pod PodStatus) string {
	if pod.Reason != "" {
		return pod.Reason
	}
	if pod.Status != "" {
		return pod.Status
	}
	return "unknown"
}
