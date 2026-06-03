package diagnostics

import (
	"errors"
	"strings"
	"testing"
)

type fakeResponse struct {
	match  string
	stdout string
	stderr string
	err    error
}

type fakeConnection struct {
	host      string
	responses []fakeResponse
}

func (f fakeConnection) RunCommand(cmd string) (string, string, error) {
	for _, resp := range f.responses {
		if strings.Contains(cmd, resp.match) {
			return resp.stdout, resp.stderr, resp.err
		}
	}
	return "", "", errors.New("unexpected command: " + cmd)
}

func (f fakeConnection) GetHost() string {
	return f.host
}

func TestCollectServerSnapshot(t *testing.T) {
	t.Parallel()

	conn := fakeConnection{
		host: "master1",
		responses: []fakeResponse{
			{match: "systemctl is-active rke2-server", stdout: "active\n"},
			{match: "test -f /etc/rancher/rke2/rke2.yaml", stdout: "yes\n"},
			{match: "grep -q ':9345 '", stdout: "yes\n"},
			{match: "grep -q ':6443 '", stdout: "yes\n"},
			{match: "kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get nodes --no-headers", stdout: "master1 Ready control-plane 1m v1.30.0\nworker1 NotReady <none> 1m v1.30.0\n"},
			{match: "kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get pods -n kube-system --no-headers", stdout: "coredns-abc 1/1 Running 0 1m\nmetrics-server-abc 0/1 CrashLoopBackOff 4 1m\nhelm-install-rke2-ingress-nginx-abc 0/1 Completed 0 1m\n"},
			{match: "df -Pk /var/lib/rancher/rke2", stdout: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 104857600 52428800 52428800 50% /\n"},
			{match: "free -m", stdout: "               total        used        free      shared  buff/cache   available\nMem:            4096        2048         256          64        1792        1024\n"},
			{match: "systemctl status rke2-server --no-pager -l", stdout: "Active: active (running)\n"},
			{match: "journalctl -u rke2-server -n 200 --no-pager", stdout: "failed to pull image goodrain.me/foo:bar\n"},
		},
	}

	snap, err := CollectServerSnapshot(conn, Context{Role: RoleServer, Host: "master1"})
	if err != nil {
		t.Fatalf("CollectServerSnapshot() error = %v", err)
	}

	if !snap.ServiceActive {
		t.Fatal("expected ServiceActive=true")
	}
	if !snap.KubeconfigExists {
		t.Fatal("expected KubeconfigExists=true")
	}
	if !snap.Port9345Listening || !snap.Port6443Listening {
		t.Fatal("expected 9345 and 6443 to be listening")
	}
	if !snap.KubectlOK {
		t.Fatal("expected KubectlOK=true")
	}
	if snap.RegisteredCount != 2 || snap.ReadyCount != 1 {
		t.Fatalf("got registered=%d ready=%d, want 2/1", snap.RegisteredCount, snap.ReadyCount)
	}
	if len(snap.NotReadyNodes) != 1 || snap.NotReadyNodes[0] != "worker1" {
		t.Fatalf("got notReadyNodes=%v, want [worker1]", snap.NotReadyNodes)
	}
	if snap.KubeSystemTotalPods != 3 || snap.KubeSystemReadyPods != 2 {
		t.Fatalf("got kube-system %d/%d ready, want 2/3", snap.KubeSystemReadyPods, snap.KubeSystemTotalPods)
	}
	if len(snap.NotReadyPods) != 1 || snap.NotReadyPods[0].Name != "metrics-server-abc" {
		t.Fatalf("got notReadyPods=%v, want metrics-server-abc only", snap.NotReadyPods)
	}
	if snap.ReasonCounts["CrashLoopBackOff"] != 1 {
		t.Fatalf("got reasonCounts=%v, want CrashLoopBackOff=1", snap.ReasonCounts)
	}
	if len(snap.JournalHighlights) == 0 {
		t.Fatal("expected journal highlights")
	}
}

func TestCollectAgentSnapshot(t *testing.T) {
	t.Parallel()

	conn := fakeConnection{
		host: "worker2",
		responses: []fakeResponse{
			{match: "systemctl is-active rke2-agent", stdout: "active\n"},
			{match: "kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get nodes --no-headers", stdout: "master1 Ready control-plane 1m v1.30.0\nworker2 NotReady <none> 1m v1.30.0\n"},
			{match: "ss -lnt", stdout: "LISTEN 0 128 0.0.0.0:10250 0.0.0.0:*\n"},
			{match: "df -Pk /var/lib/rancher/rke2", stdout: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 104857600 52428800 52428800 50% /\n"},
			{match: "free -m", stdout: "               total        used        free      shared  buff/cache   available\nMem:            4096        2048         256          64        1792        1024\n"},
			{match: "systemctl status rke2-agent --no-pager -l", stdout: "Active: active (running)\n"},
			{match: "journalctl -u rke2-agent -n 200 --no-pager", stdout: "waiting for node registration\n"},
		},
	}

	snap, err := CollectAgentSnapshot(conn, Context{Role: RoleAgent, Host: "worker2"})
	if err != nil {
		t.Fatalf("CollectAgentSnapshot() error = %v", err)
	}

	if !snap.ServiceActive {
		t.Fatal("expected ServiceActive=true")
	}
	if !snap.NodeRegistered {
		t.Fatal("expected NodeRegistered=true")
	}
	if snap.NodeReady {
		t.Fatal("expected NodeReady=false")
	}
	if !snap.Port10250Listening {
		t.Fatal("expected Port10250Listening=true")
	}
}

func TestCollectImportantLinesKeepsRemoteDialerEvenAfterNoisyFailures(t *testing.T) {
	t.Parallel()

	var b strings.Builder
	for i := 0; i < 12; i++ {
		b.WriteString("Jun 03 rke2[2049]: failed noisy bootstrap line\n")
	}
	b.WriteString(`Jun 03 rke2[2049]: time="2026-06-03T17:02:06+08:00" level=error msg="Remotedialer proxy error; reconnecting..." error="dial tcp 180.184.172.25:9345: connect: connection timed out" url="wss://180.184.172.25:9345/v1-rke2/connect"`)
	b.WriteString("\n")

	lines := collectImportantLines(b.String())
	if !containsLine(lines, "Remotedialer proxy error") {
		t.Fatalf("got lines=%v, want remotedialer line preserved", lines)
	}
	if len(lines) > 10 {
		t.Fatalf("got %d lines, want capped highlights", len(lines))
	}
}

func containsLine(lines []string, want string) bool {
	for _, line := range lines {
		if strings.Contains(line, want) {
			return true
		}
	}
	return false
}
