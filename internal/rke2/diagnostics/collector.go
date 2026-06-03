package diagnostics

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	rke2BinDir         = "/var/lib/rancher/rke2/bin"
	rke2KubeconfigFile = "/etc/rancher/rke2/rke2.yaml"
	rke2RegistryConfig = "/etc/rancher/rke2/registries.yaml"
)

type Connection interface {
	RunCommand(cmd string) (stdout, stderr string, err error)
	GetHost() string
}

func CollectServerSnapshot(conn Connection, ctx Context) (ProbeSnapshot, error) {
	snap := ProbeSnapshot{
		ReasonCounts: make(map[string]int),
	}

	snap.ServiceActive = commandEquals(conn, "systemctl is-active rke2-server", "active")
	snap.ServiceStatusLines = collectImportantLines(runCommandOutput(conn, "systemctl status rke2-server --no-pager -l"))
	snap.KubeconfigExists = commandEquals(conn, fmt.Sprintf("test -f %s && echo yes || echo no", rke2KubeconfigFile), "yes")
	snap.Port9345Listening = commandEquals(conn, "ss -lnt | grep -q ':9345 ' && echo yes || echo no", "yes")
	snap.Port6443Listening = commandEquals(conn, "ss -lnt | grep -q ':6443 ' && echo yes || echo no", "yes")

	nodesOutput, _, nodesErr := conn.RunCommand(fmt.Sprintf("%s/kubectl --kubeconfig %s get nodes --no-headers", rke2BinDir, rke2KubeconfigFile))
	if nodesErr == nil {
		snap.KubectlOK = true
		populateNodeSummary(&snap, nodesOutput, ctx.Host)
	}

	podsOutput, _, podsErr := conn.RunCommand(fmt.Sprintf("%s/kubectl --kubeconfig %s get pods -n kube-system --no-headers", rke2BinDir, rke2KubeconfigFile))
	if podsErr == nil {
		populatePodSummary(&snap, podsOutput)
	}

	snap.DiskAvailableKB = parseDiskAvailableKB(runCommandOutput(conn, "df -Pk /var/lib/rancher/rke2"))
	snap.AvailableMemoryMB = parseAvailableMemoryMB(runCommandOutput(conn, "free -m"))
	snap.RegistryConfigPresent = commandEquals(conn, fmt.Sprintf("test -f %s && echo yes || echo no", rke2RegistryConfig), "yes")
	snap.JournalHighlights = collectImportantLines(runCommandOutput(conn, "journalctl -u rke2-server -n 200 --no-pager"))

	return snap, nil
}

func CollectAgentSnapshot(conn Connection, ctx Context) (ProbeSnapshot, error) {
	snap := ProbeSnapshot{
		ReasonCounts: make(map[string]int),
	}

	snap.ServiceActive = commandEquals(conn, "systemctl is-active rke2-agent", "active")
	snap.ServiceStatusLines = collectImportantLines(runCommandOutput(conn, "systemctl status rke2-agent --no-pager -l"))
	snap.Port10250Listening = strings.Contains(runCommandOutput(conn, "ss -lnt"), ":10250")

	nodesOutput, _, nodesErr := conn.RunCommand(fmt.Sprintf("%s/kubectl --kubeconfig %s get nodes --no-headers", rke2BinDir, rke2KubeconfigFile))
	if nodesErr == nil {
		populateNodeSummary(&snap, nodesOutput, ctx.Host)
	}

	snap.DiskAvailableKB = parseDiskAvailableKB(runCommandOutput(conn, "df -Pk /var/lib/rancher/rke2"))
	snap.AvailableMemoryMB = parseAvailableMemoryMB(runCommandOutput(conn, "free -m"))
	snap.JournalHighlights = collectImportantLines(runCommandOutput(conn, "journalctl -u rke2-agent -n 200 --no-pager"))

	return snap, nil
}

func commandEquals(conn Connection, cmd, want string) bool {
	stdout, _, err := conn.RunCommand(cmd)
	return err == nil && strings.TrimSpace(stdout) == want
}

func runCommandOutput(conn Connection, cmd string) string {
	stdout, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		if stderr != "" {
			return stderr
		}
		return stdout
	}
	if stdout != "" {
		return stdout
	}
	return stderr
}

func populateNodeSummary(snap *ProbeSnapshot, output, host string) {
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}

		name := fields[0]
		status := fields[1]
		snap.RegisteredCount++
		if status == "Ready" {
			snap.ReadyCount++
		} else {
			snap.NotReadyNodes = append(snap.NotReadyNodes, name)
		}

		if name == host {
			snap.NodeRegistered = true
			snap.NodeReady = status == "Ready"
		}
	}
}

func populatePodSummary(snap *ProbeSnapshot, output string) {
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}

		pod := PodStatus{
			Name:   fields[0],
			Status: fields[2],
			Reason: fields[2],
		}
		snap.KubeSystemTotalPods++

		if isReadyPod(fields[1], fields[2]) {
			pod.Ready = true
			snap.KubeSystemReadyPods++
			continue
		}

		snap.NotReadyPods = append(snap.NotReadyPods, pod)
		snap.ReasonCounts[pod.Reason]++
	}
}

func isReadyPod(readyColumn, status string) bool {
	if status == "Completed" {
		return true
	}

	parts := strings.SplitN(readyColumn, "/", 2)
	if len(parts) != 2 {
		return false
	}
	return parts[0] == parts[1]
}

func parseDiskAvailableKB(output string) int64 {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) < 2 {
		return 0
	}
	fields := strings.Fields(lines[1])
	if len(fields) < 4 {
		return 0
	}
	value, err := strconv.ParseInt(fields[3], 10, 64)
	if err != nil {
		return 0
	}
	return value
}

func parseAvailableMemoryMB(output string) int64 {
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 7 && fields[0] == "Mem:" {
			value, err := strconv.ParseInt(fields[6], 10, 64)
			if err != nil {
				return 0
			}
			return value
		}
	}
	return 0
}

func collectImportantLines(output string) []string {
	priorityKeywords := []string{
		"remotedialer", "connect to proxy", "/v1-rke2/connect", ":9345",
	}
	generalKeywords := []string{
		"failed", "error", "timeout", "x509", "certificate", "no space",
		"permission denied", "connection refused", "no such host", "imagepull",
		"failed to pull", "not found", "etcd", "apiserver", "crashloopbackoff",
	}

	var priorityLines []string
	var generalLines []string
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if hasKeyword(lower, priorityKeywords) {
			priorityLines = append(priorityLines, trimmed)
			continue
		}
		for _, keyword := range generalKeywords {
			if strings.Contains(lower, keyword) {
				generalLines = append(generalLines, trimmed)
				break
			}
		}
	}

	lines := append(dedupeStrings(priorityLines), generalLines...)
	if len(lines) == 0 {
		for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed != "" {
				lines = append(lines, trimmed)
			}
		}
	}

	if len(lines) > 10 {
		return lines[:10]
	}
	return lines
}

func hasKeyword(line string, keywords []string) bool {
	for _, keyword := range keywords {
		if strings.Contains(line, keyword) {
			return true
		}
	}
	return false
}

func dedupeStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func HighlightLines(output string) []string {
	return collectImportantLines(output)
}
