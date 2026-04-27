package rke2

import (
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
)

func TestRenderWorkerFailureReportsUsesClusterStateAndAgentLogs(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	clusterConn := &scriptedConnection{
		host: "master1",
		responses: map[string][]scriptedResponse{
			"/var/lib/rancher/rke2/bin/kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get nodes --no-headers": {
				{stdout: "master1 Ready control-plane 1m v1.30.0\nworker1 NotReady <none> 10s v1.30.0\nworker2 Ready <none> 10s v1.30.0\n"},
			},
		},
	}

	workerConn := &scriptedConnection{
		host: "worker1",
		responses: map[string][]scriptedResponse{
			"systemctl is-active rke2-agent": {
				{stdout: "active\n"},
			},
			"systemctl status rke2-agent --no-pager -l": {
				{stdout: "Active: active (running)\n"},
			},
			"ss -lnt": {
				{stdout: "LISTEN 0 128 0.0.0.0:10250 0.0.0.0:*\n"},
			},
			"/var/lib/rancher/rke2/bin/kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get nodes --no-headers": {
				{stderr: "no kubeconfig\n"},
			},
			"df -Pk /var/lib/rancher/rke2": {
				{stdout: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 104857600 52428800 52428800 50% /\n"},
			},
			"free -m": {
				{stdout: "               total        used        free      shared  buff/cache   available\nMem:            4096        2048         256          64        1792        1024\n"},
			},
			"journalctl -u rke2-agent -n 200 --no-pager": {
				{stdout: "failed to pull image goodrain.me/rke2-runtime:latest\n"},
			},
		},
	}

	var connectCalls []string
	reports, err := RenderWorkerFailureReports(
		clusterConn,
		[]*v1alpha1.HostConfig{
			{Name: "worker1", Address: "10.0.0.11", User: "root"},
			{Name: "worker2", Address: "10.0.0.12", User: "root"},
		},
		func(host *v1alpha1.HostConfig) (Connection, error) {
			connectCalls = append(connectCalls, host.Name)
			if host.Name == "worker1" {
				return workerConn, nil
			}
			t.Fatalf("unexpected connect call for %s", host.Name)
			return nil, nil
		},
		"Wait cluster ready",
	)
	if err != nil {
		t.Fatalf("RenderWorkerFailureReports() error = %v", err)
	}
	if len(connectCalls) != 1 || connectCalls[0] != "worker1" {
		t.Fatalf("connectCalls=%v, want [worker1]", connectCalls)
	}
	if len(reports) != 1 {
		t.Fatalf("reports=%v, want exactly one report", reports)
	}

	report := reports[0]
	for _, want := range []string{
		"failed: [worker1] Wait cluster ready timed out",
		"message: [worker1] stage: wait node ready",
		"message: [worker1] evidence: node_registered=true",
		"message: [worker1] evidence: node_ready=false",
		"message: [worker1] evidence: failed to pull image goodrain.me/rke2-runtime:latest",
		`command: [worker1] ssh root@10.0.0.11 "journalctl -u rke2-agent -n 200 --no-pager"`,
	} {
		if !strings.Contains(report, want) {
			t.Fatalf("got report=%q, want substring %q", report, want)
		}
	}
}
