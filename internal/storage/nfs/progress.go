package nfs

import (
	"fmt"
	"sort"
	"strings"
)

type ProvisionerStatus struct {
	Namespace        string
	Ready            bool
	ReadyReplicas    int32
	ExpectedReplicas int32
	Pods             []ProvisionerPodStatus
}

type ProvisionerPodStatus struct {
	Name    string
	Node    string
	Status  string
	Reason  string
	Message string
	Ready   bool
}

func renderProvisionerWaitLines(status *ProvisionerStatus) []string {
	if status == nil {
		return nil
	}

	if len(status.Pods) == 0 {
		return []string{
			fmt.Sprintf("message: [%s] waiting for NFS provisioner pods to appear", status.Namespace),
		}
	}

	lines := []string{
		fmt.Sprintf(
			"message: [%s] waiting for NFS provisioner (%d/%d ready): %s",
			status.Namespace,
			status.ReadyReplicas,
			status.ExpectedReplicas,
			summarizeProvisionerBlockingPods(status.Pods),
		),
	}

	if blockingStates := summarizeProvisionerBlockingStates(status.Pods); blockingStates != "" {
		lines = append(lines, fmt.Sprintf("message: [%s] blocking states: %s", status.Namespace, blockingStates))
	}

	if eventLine := summarizeProvisionerEvent(status.Pods); eventLine != "" {
		lines = append(lines, fmt.Sprintf("message: [%s] recent event: %s", status.Namespace, eventLine))
	}

	if hasProvisionerAccessDeniedEvent(status.Pods) {
		lines = append(lines,
			fmt.Sprintf("message: [%s] possible cause: NFS server denied the mount request", status.Namespace),
			fmt.Sprintf("message: [%s] check: verify /etc/exports allows all Kubernetes node IPs, run exportfs -ra on the NFS server, then test mount from the blocked node with mount -t nfs -o nolock,vers=3 <server>:<path> /mnt", status.Namespace),
		)
	}

	return lines
}

func summarizeProvisionerBlockingPods(pods []ProvisionerPodStatus) string {
	blocking := make([]string, 0, len(pods))
	totalBlocking := 0
	for _, pod := range pods {
		if pod.Ready {
			continue
		}
		totalBlocking++
		if len(blocking) < 5 {
			blocking = append(blocking, fmt.Sprintf("%s@%s(%s)", pod.Name, provisionerNodeLabel(pod), provisionerPodReasonLabel(pod)))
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

func summarizeProvisionerBlockingStates(pods []ProvisionerPodStatus) string {
	counts := make(map[string]int)
	for _, pod := range pods {
		if pod.Ready {
			continue
		}
		counts[provisionerPodReasonLabel(pod)]++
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

func summarizeProvisionerEvent(pods []ProvisionerPodStatus) string {
	for _, pod := range pods {
		if pod.Message == "" {
			continue
		}
		return fmt.Sprintf("%s: %s", pod.Name, pod.Message)
	}
	return ""
}

func hasProvisionerAccessDeniedEvent(pods []ProvisionerPodStatus) bool {
	for _, pod := range pods {
		if strings.Contains(strings.ToLower(pod.Message), "access denied by server") {
			return true
		}
	}
	return false
}

func provisionerPodReasonLabel(pod ProvisionerPodStatus) string {
	if pod.Reason != "" {
		return pod.Reason
	}
	if pod.Status != "" {
		return pod.Status
	}
	return "unknown"
}

func provisionerNodeLabel(pod ProvisionerPodStatus) string {
	if pod.Node != "" {
		return pod.Node
	}
	return "unscheduled"
}
