package rainbond

import (
	"fmt"
	"sort"
	"strings"
)

func renderOperatorWaitLines(namespace string, readyReplicas, replicas int32) []string {
	return []string{
		fmt.Sprintf("message: [%s] waiting for rainbond-operator: %d/%d replicas ready", namespace, readyReplicas, replicas),
	}
}

func renderDeploymentWaitLines(status *DeploymentStatus) []string {
	if status == nil {
		return nil
	}

	readyPods, totalPods := deploymentPodCounts(status.Pods)
	if totalPods == 0 {
		return []string{
			fmt.Sprintf("message: [%s] waiting for Rainbond pods to appear", status.Namespace),
		}
	}

	lines := []string{
		fmt.Sprintf(
			"message: [%s] waiting for Rainbond pods (%d/%d ready): %s",
			status.Namespace,
			readyPods,
			totalPods,
			summarizeRainbondBlockingPods(status.Pods),
		),
	}

	if blockingStates := summarizeRainbondBlockingStates(status.Pods); blockingStates != "" {
		lines = append(lines, fmt.Sprintf("message: [%s] blocking states: %s", status.Namespace, blockingStates))
	}

	return lines
}

func deploymentPodCounts(pods []PodStatus) (ready, total int) {
	total = len(pods)
	for _, pod := range pods {
		if pod.Ready {
			ready++
		}
	}
	return ready, total
}

func summarizeRainbondBlockingPods(pods []PodStatus) string {
	blocking := make([]string, 0, len(pods))
	for _, pod := range pods {
		if pod.Ready {
			continue
		}
		blocking = append(blocking, fmt.Sprintf("%s(%s)", pod.Name, podReasonLabel(pod)))
		if len(blocking) == 5 {
			break
		}
	}
	if len(blocking) == 0 {
		return "none"
	}

	totalBlocking := 0
	for _, pod := range pods {
		if !pod.Ready {
			totalBlocking++
		}
	}
	if extra := totalBlocking - len(blocking); extra > 0 {
		blocking = append(blocking, fmt.Sprintf("+%d more", extra))
	}

	return strings.Join(blocking, ", ")
}

func summarizeRainbondBlockingStates(pods []PodStatus) string {
	counts := make(map[string]int)
	for _, pod := range pods {
		if pod.Ready {
			continue
		}
		counts[podReasonLabel(pod)]++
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

func podReasonLabel(pod PodStatus) string {
	if pod.Reason != "" {
		return pod.Reason
	}
	if pod.Status != "" {
		return pod.Status
	}
	return "unknown"
}
