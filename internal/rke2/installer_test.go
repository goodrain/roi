package rke2

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rainbond/rainbond-offline-installer/internal/rke2/diagnostics"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
)

type scriptedResponse struct {
	match  string
	stdout string
	stderr string
	err    error
}

type scriptedConnection struct {
	host      string
	responses map[string][]scriptedResponse
}

func (s *scriptedConnection) RunCommand(cmd string) (string, string, error) {
	for match, responses := range s.responses {
		if strings.Contains(cmd, match) {
			if len(responses) == 0 {
				break
			}
			resp := responses[0]
			s.responses[match] = responses[1:]
			return resp.stdout, resp.stderr, resp.err
		}
	}
	return "", "", nil
}

func (s *scriptedConnection) Upload(localPath, remotePath string) error {
	return nil
}

func (s *scriptedConnection) WriteFile(path, content string, mode int) error {
	return nil
}

func (s *scriptedConnection) ReadFile(path string) (string, error) {
	return "", nil
}

func (s *scriptedConnection) GetHost() string {
	return s.host
}

func TestWaitServerReadyWithReporterShowsProgress(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "master1",
		responses: map[string][]scriptedResponse{
			"systemctl is-active rke2-server": {
				{stdout: "inactive\n"},
				{stdout: "active\n"},
				{stdout: "active\n"},
				{stdout: "active\n"},
				{stdout: "active\n"},
			},
			"test -f /etc/rancher/rke2/rke2.yaml": {
				{stdout: "yes\n"},
				{stdout: "yes\n"},
				{stdout: "yes\n"},
				{stdout: "yes\n"},
			},
			"grep -q ':9345 '": {
				{stdout: "yes\n"},
				{stdout: "yes\n"},
				{stdout: "yes\n"},
				{stdout: "yes\n"},
			},
			"grep -q ':6443 '": {
				{stdout: "no\n"},
				{stdout: "no\n"},
				{stdout: "yes\n"},
				{stdout: "yes\n"},
			},
			"/var/lib/rancher/rke2/bin/kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get nodes --no-headers": {
				{stderr: "apiserver not ready\n", err: errors.New("apiserver not ready")},
				{stderr: "apiserver not ready\n", err: errors.New("apiserver not ready")},
				{stdout: "master1 Ready control-plane 1m v1.30.0\n"},
				{stdout: "master1 Ready control-plane 1m v1.30.0\n"},
			},
			"/var/lib/rancher/rke2/bin/kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get pods -n kube-system --no-headers": {
				{stdout: "coredns-abc 0/1 Pending 0 1m\n"},
				{stdout: "coredns-abc 0/1 Pending 0 1m\n"},
				{stdout: "coredns-abc 1/1 Running 0 1m\n"},
				{stdout: "coredns-abc 1/1 Running 0 1m\n"},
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
				{stdout: "startup ok\n"},
				{stdout: "startup ok\n"},
			},
		},
	}

	var outputs []string
	err := NewInstaller("v1.30.0", "token").waitServerReadyWithReporter(
		conn,
		diagnostics.Context{Role: diagnostics.RoleServer, Host: "master1", StepTitle: "Install first server"},
		5*time.Second,
		time.Millisecond,
		func(msg string) {
			outputs = append(outputs, msg)
		},
	)
	if err != nil {
		t.Fatalf("waitServerReadyWithReporter() error = %v", err)
	}

	joined := strings.Join(outputs, "\n")
	if !strings.Contains(joined, "[systemd starting 1/4]") {
		t.Fatalf("got output=%q, want systemd step block", joined)
	}
	if !strings.Contains(joined, "[api ready 2/4]") {
		t.Fatalf("got output=%q, want api step block", joined)
	}
	if !strings.Contains(joined, "[kube-system ready 3/4]") {
		t.Fatalf("got output=%q, want kube-system step block", joined)
	}
	if strings.Contains(joined, "Stage:") || strings.Contains(joined, "Host:") || strings.Contains(joined, "Elapsed:") {
		t.Fatalf("got output=%q, want compact step block output", joined)
	}
}
