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
	for _, want := range []string{
		"[WaitClusterReady] Wait cluster ready",
		"message: [master1] waiting for cluster readiness: registered 2/2, ready 1/2, waiting nodes worker1",
		"message: [master1] kube-system pods 0/2 ready: coredns-abc(ImagePullBackOff), metrics-server-abc(Pending)",
		"stdout: [master1] failed to pull image goodrain.me/foo:bar",
		"failed: [master1] Wait cluster ready timed out",
		"command: [master1] ssh root@master1 \"systemctl status rke2-server --no-pager -l\"",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got output=%q, want substring %q", joined, want)
		}
	}
	if strings.Contains(joined, "Progress:") || strings.Contains(joined, "Elapsed:") || strings.Contains(joined, "Detail logs:") || strings.Contains(joined, "done") {
		t.Fatalf("got output=%q, want Kubekey-style failure output", joined)
	}
}

func TestWaitForAdditionalServerReadyWithReporterShowsProgressAndSuccess(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	nodeConn := &scriptedConnection{
		host: "node-180",
		responses: map[string][]scriptedResponse{
			"systemctl is-active rke2-server": {
				{stdout: "inactive\n"},
				{stdout: "active\n"},
				{stdout: "active\n"},
				{stdout: "active\n"},
			},
			"grep -q ':9345 '": {
				{stdout: "no\n"},
				{stdout: "yes\n"},
				{stdout: "yes\n"},
				{stdout: "yes\n"},
			},
		},
	}
	clusterConn := &scriptedConnection{
		host: "node-181",
		responses: map[string][]scriptedResponse{
			"/var/lib/rancher/rke2/bin/kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get nodes --no-headers": {
				{stdout: "node-181 Ready control-plane 1m v1.30.0\n"},
				{stdout: "node-181 Ready control-plane 1m v1.30.0\n"},
				{stdout: "node-181 Ready control-plane 1m v1.30.0\nnode-180 NotReady control-plane 5s v1.30.0\n"},
				{stdout: "node-181 Ready control-plane 1m v1.30.0\nnode-180 Ready control-plane 10s v1.30.0\n"},
			},
		},
	}

	var outputs []string
	err := waitForAdditionalServerReadyWithReporter(
		nodeConn,
		clusterConn,
		"node-180",
		"172.16.0.180",
		5*time.Second,
		time.Millisecond,
		func(msg string) {
			outputs = append(outputs, msg)
		},
	)
	if err != nil {
		t.Fatalf("waitForAdditionalServerReadyWithReporter() error = %v", err)
	}

	joined := strings.Join(outputs, "\n")
	for _, want := range []string{
		"[WaitAdditionalServerJoin] Wait additional server join",
		"message: [node-180] waiting for rke2-server startup: service inactive, supervisor port :9345 down",
		"message: [node-180] waiting for node registration: service active, supervisor port :9345 up, node registration pending",
		"message: [node-180] waiting for node readiness: node registered yes, node ready no",
		"success: [node-180] server joined cluster",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got output=%q, want substring %q", joined, want)
		}
	}
}

func TestWaitForAdditionalServerReadyWithReporterShowsFailureCommands(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	nodeConn := &scriptedConnection{
		host: "node-180",
		responses: map[string][]scriptedResponse{
			"systemctl is-active rke2-server": {
				{stdout: "active\n"},
				{stdout: "active\n"},
			},
			"grep -q ':9345 '": {
				{stdout: "yes\n"},
				{stdout: "yes\n"},
			},
		},
	}
	clusterConn := &scriptedConnection{
		host: "node-181",
		responses: map[string][]scriptedResponse{
			"/var/lib/rancher/rke2/bin/kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get nodes --no-headers": {
				{stdout: "node-181 Ready control-plane 1m v1.30.0\n"},
				{stdout: "node-181 Ready control-plane 1m v1.30.0\n"},
			},
		},
	}

	var outputs []string
	err := waitForAdditionalServerReadyWithReporter(
		nodeConn,
		clusterConn,
		"node-180",
		"172.16.0.180",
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
	for _, want := range []string{
		"failed: [node-180] Wait additional server join timed out",
		`command: [node-180] ssh root@172.16.0.180 "systemctl status rke2-server --no-pager -l"`,
		`command: [node-180] ssh root@172.16.0.180 "journalctl -u rke2-server -n 200 --no-pager"`,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got output=%q, want substring %q", joined, want)
		}
	}
}

func TestWaitForAgentServiceReadyWithReporterShowsFailureCommands(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	nodeConn := &scriptedConnection{
		host: "worker1",
		responses: map[string][]scriptedResponse{
			"systemctl is-active rke2-agent": {
				{stdout: "inactive\n"},
				{stdout: "inactive\n"},
			},
			"systemctl status rke2-agent --no-pager -l": {
				{stdout: "Active: activating (auto-restart)\n"},
			},
			"journalctl -u rke2-agent -n 200 --no-pager": {
				{stdout: "failed to pull image goodrain.me/rke2-runtime:latest\n"},
			},
		},
	}

	var outputs []string
	err := waitForAgentServiceReadyWithReporter(
		nodeConn,
		diagnostics.Context{Role: diagnostics.RoleAgent, Host: "worker1", Address: "172.16.0.201", StepTitle: "Wait agent service active"},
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
	for _, want := range []string{
		"failed: [worker1] Wait agent service active timed out",
		"message: [worker1] stage: wait service active",
		"message: [worker1] evidence: failed to pull image goodrain.me/rke2-runtime:latest",
		`command: [worker1] ssh root@172.16.0.201 "systemctl status rke2-agent --no-pager -l"`,
		`command: [worker1] ssh root@172.16.0.201 "journalctl -u rke2-agent -n 200 --no-pager"`,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got output=%q, want substring %q", joined, want)
		}
	}
}
