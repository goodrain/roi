package rke2

import (
	"strings"
	"testing"
	"time"

	"github.com/rainbond/rainbond-offline-installer/internal/rke2/diagnostics"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
)

func TestWaitForNodesWithReporterShowsClusterProgressAndFailure(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "master1",
		responses: map[string][]scriptedResponse{
			"/var/lib/rancher/rke2/bin/kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get nodes --no-headers": {
				{stdout: "master1 Ready control-plane 1m v1.30.0\nworker1 NotReady <none> 1m v1.30.0\n"},
				{stdout: "master1 Ready control-plane 1m v1.30.0\nworker1 NotReady <none> 1m v1.30.0\n"},
			},
			"systemctl is-active rke2-server": {
				{stdout: "active\n"},
				{stdout: "active\n"},
			},
			"test -f /etc/rancher/rke2/rke2.yaml": {
				{stdout: "yes\n"},
				{stdout: "yes\n"},
			},
			"grep -q ':9345 '": {
				{stdout: "yes\n"},
				{stdout: "yes\n"},
			},
			"grep -q ':6443 '": {
				{stdout: "yes\n"},
				{stdout: "yes\n"},
			},
			"/var/lib/rancher/rke2/bin/kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get pods -n kube-system --no-headers": {
				{stdout: "coredns-abc 0/1 ImagePullBackOff 0 1m\nmetrics-server-abc 0/1 Pending 0 1m\n"},
				{stdout: "coredns-abc 0/1 ImagePullBackOff 0 1m\nmetrics-server-abc 0/1 Pending 0 1m\n"},
			},
			"df -Pk /var/lib/rancher/rke2": {
				{stdout: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 104857600 52428800 52428800 50% /\n"},
				{stdout: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 104857600 52428800 52428800 50% /\n"},
			},
			"free -m": {
				{stdout: "               total        used        free      shared  buff/cache   available\nMem:            4096        2048         256          64        1792        1024\n"},
				{stdout: "               total        used        free      shared  buff/cache   available\nMem:            4096        2048         256          64        1792        1024\n"},
			},
			"test -f /etc/rancher/rke2/registries.yaml": {
				{stdout: "yes\n"},
				{stdout: "yes\n"},
			},
			"systemctl status rke2-server --no-pager -l": {
				{stdout: "Active: active (running)\n"},
				{stdout: "Active: active (running)\n"},
			},
			"journalctl -u rke2-server -n 200 --no-pager": {
				{stdout: "failed to pull image goodrain.me/foo:bar\n"},
				{stdout: "failed to pull image goodrain.me/foo:bar\n"},
			},
		},
	}

	var outputs []string
	err := waitForNodesWithReporter(
		conn,
		2,
		diagnostics.Context{Role: diagnostics.RoleServer, Host: "master1", StepTitle: "Wait cluster ready"},
		3*time.Millisecond,
		time.Millisecond,
		func(msg string) {
			outputs = append(outputs, msg)
		},
	)
	if err == nil {
		t.Fatal("expected timeout error")
	}

	joined := strings.Join(outputs, "\n")
	if !strings.Contains(joined, "[cluster ready 1/1]") {
		t.Fatalf("got output=%q, want cluster step block", joined)
	}
	if !strings.Contains(joined, "registered=2/2") || !strings.Contains(joined, "ready=1/2") {
		t.Fatalf("got output=%q, want registered/ready counts", joined)
	}
	if strings.Contains(joined, "Progress:") || strings.Contains(joined, "Elapsed:") {
		t.Fatalf("got output=%q, want compact step block output", joined)
	}
	if !strings.Contains(joined, "Detail logs:") {
		t.Fatalf("got output=%q, want detail log commands on failure", joined)
	}
}
