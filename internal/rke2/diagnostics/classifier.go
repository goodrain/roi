package diagnostics

import (
	"fmt"
	"strings"
)

func ClassifyFailure(stage Stage, ctx Context, snap ProbeSnapshot) *Diagnosis {
	diag := &Diagnosis{
		Stage:          stage,
		EvidenceLines:  buildEvidence(stage, snap),
		PossibleCauses: []string{},
		WhatToCheck:    []string{},
	}

	text := strings.ToLower(strings.Join(append(append([]string{}, snap.JournalHighlights...), snap.ServiceStatusLines...), "\n"))

	add := func(cause string, checks ...string) {
		if !contains(diag.PossibleCauses, cause) {
			diag.PossibleCauses = append(diag.PossibleCauses, cause)
		}
		for _, check := range checks {
			if !contains(diag.WhatToCheck, check) {
				diag.WhatToCheck = append(diag.WhatToCheck, check)
			}
		}
	}

	if strings.Contains(text, "failed to pull") || snap.ReasonCounts["ImagePullBackOff"] > 0 {
		add(
			"Offline images are missing or failed to import.",
			"Confirm required offline images exist.",
			"Confirm /etc/rancher/rke2/registries.yaml is correct.",
		)
	}
	if strings.Contains(text, "x509") || strings.Contains(text, "certificate") {
		add(
			"Registry TLS or certificate configuration is incorrect.",
			"Confirm private registry CA or TLS settings.",
			"Confirm /etc/rancher/rke2/registries.yaml is correct.",
		)
	}
	if strings.Contains(text, "no such host") || strings.Contains(text, "lookup ") {
		add(
			"DNS or host name resolution is failing.",
			"Confirm registry and host name DNS resolution.",
			"Confirm node /etc/hosts or DNS configuration.",
		)
	}
	if isRemoteDialerProxyFailure(text) {
		add(
			"RKE2 is trying to join a server endpoint whose supervisor port 9345 is unreachable.",
			"Check /etc/rancher/rke2/config.yaml for an unexpected server: value.",
			"Confirm the server IP in config.yaml is correct and reachable on TCP 9345.",
			"For the first server, remove the server: value so it initializes the cluster instead of joining another server.",
		)
	}
	if strings.Contains(text, "no space left on device") || snap.DiskAvailableKB > 0 && snap.DiskAvailableKB < 5*1024*1024 {
		add(
			"Node disk space is insufficient.",
			"Confirm disk space on /var/lib/rancher/rke2.",
			"Clean up old images or logs before retrying.",
		)
	}
	if snap.AvailableMemoryMB > 0 && snap.AvailableMemoryMB < 512 {
		add(
			"Node available memory is too low.",
			"Confirm the node has enough free memory.",
			"Reduce competing workloads before retrying.",
		)
	}
	if isEtcdTimeout(text) {
		add(
			"etcd startup or synchronization is failing.",
			"Confirm etcd ports and data directory health.",
			"Confirm disk I/O and network connectivity between server nodes.",
		)
	}
	if stage == StageWaitNodeReady && snap.NodeRegistered && !snap.NodeReady {
		add(
			"Node is registered but still NotReady.",
			"Confirm kubelet and CNI related components are healthy.",
			"Check the node conditions and kube-system pods.",
		)
	}
	if stage == StageWaitAPIReady && snap.ServiceActive && !snap.Port6443Listening {
		add(
			"RKE2 service started but the Kubernetes API is not listening yet.",
			"Confirm etcd and apiserver startup logs.",
			"Confirm ports 9345 and 6443 are not blocked or occupied.",
		)
	}

	if len(diag.PossibleCauses) == 0 {
		add(
			"RKE2 did not become ready in time, likely due to an environment problem.",
			"Check the service status and recent journal logs.",
			"Check disk, memory, network, and registry configuration.",
		)
	}

	return diag
}

func isRemoteDialerProxyFailure(text string) bool {
	return (strings.Contains(text, "remotedialer proxy error") ||
		strings.Contains(text, "failed to connect to proxy") ||
		strings.Contains(text, "/v1-rke2/connect")) &&
		(strings.Contains(text, ":9345") || strings.Contains(text, "9345"))
}

func isEtcdTimeout(text string) bool {
	hasEtcd := strings.Contains(text, "etcdserver") ||
		strings.Contains(text, "etcd-client") ||
		strings.Contains(text, "etcd ")
	hasTimeout := strings.Contains(text, "deadline exceeded") ||
		strings.Contains(text, "timed out") ||
		strings.Contains(text, "timeout")
	return hasEtcd && hasTimeout
}

func buildEvidence(stage Stage, snap ProbeSnapshot) []string {
	var lines []string

	for _, line := range priorityEvidenceLines(snap.JournalHighlights) {
		lines = append(lines, line)
		if len(lines) >= 3 {
			break
		}
	}

	switch stage {
	case StageWaitKubeSystemPods:
		if snap.KubeSystemTotalPods > 0 {
			lines = append(lines, fmt.Sprintf("kube-system ready=%d/%d", snap.KubeSystemReadyPods, snap.KubeSystemTotalPods))
		}
		for _, pod := range snap.NotReadyPods {
			lines = append(lines, fmt.Sprintf("%s: %s", pod.Name, pod.Reason))
			if len(lines) >= 5 {
				break
			}
		}
	case StageWaitNodeReady:
		lines = append(lines, fmt.Sprintf("node_registered=%t", snap.NodeRegistered))
		lines = append(lines, fmt.Sprintf("node_ready=%t", snap.NodeReady))
	case StageWaitClusterReady:
		lines = append(lines, fmt.Sprintf("registered=%d ready=%d", snap.RegisteredCount, snap.ReadyCount))
		if len(snap.NotReadyNodes) > 0 {
			lines = append(lines, fmt.Sprintf("not_ready_nodes=%v", snap.NotReadyNodes))
		}
	default:
		lines = append(lines, fmt.Sprintf("service_active=%t", snap.ServiceActive))
		lines = append(lines, fmt.Sprintf("kubectl_ok=%t", snap.KubectlOK))
		if !snap.Port6443Listening {
			lines = append(lines, "port 6443 is not listening")
		}
	}

	lines = append(lines, snap.JournalHighlights...)
	if len(lines) > 10 {
		lines = lines[:10]
	}
	return dedupe(lines)
}

func priorityEvidenceLines(lines []string) []string {
	priorities := []string{
		"remotedialer proxy error",
		"failed to connect to proxy",
		"/v1-rke2/connect",
		":9345",
	}

	var out []string
	for _, line := range lines {
		lower := strings.ToLower(line)
		for _, priority := range priorities {
			if strings.Contains(lower, priority) {
				out = append(out, line)
				break
			}
		}
	}
	return dedupe(out)
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func dedupe(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}
