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
	commands  []string
	uploads   []string
}

func (s *scriptedConnection) RunCommand(cmd string) (string, string, error) {
	s.commands = append(s.commands, cmd)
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
	s.uploads = append(s.uploads, localPath+" -> "+remotePath)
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
	for _, want := range []string{
		"[InstallFirstServer] Install first server",
		"message: [master1] waiting for rke2-server startup: service inactive, kubeconfig exists, supervisor port :9345 up",
		"message: [master1] waiting for Kubernetes API: port :6443 down, kubectl failed",
		"message: [master1] waiting for kube-system pods (0/1 ready): coredns-abc(Pending)",
		"stdout: [master1] startup ok",
		"success: [master1] RKE2 server is ready",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got output=%q, want substring %q", joined, want)
		}
	}
	if strings.Contains(joined, "Stage:") || strings.Contains(joined, "Host:") || strings.Contains(joined, "Elapsed:") || strings.Contains(joined, "done") {
		t.Fatalf("got output=%q, want Kubekey-style event output", joined)
	}
}

func TestInstallRKE2UsingScriptUsesOnlineCommandInOnlineMode(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	conn := &scriptedConnection{
		host:      "master1",
		responses: map[string][]scriptedResponse{},
	}

	installer := NewInstallerWithMirror("v1.30.4+rke2r1", "token", RKE2BinaryURLCN)
	installer.SetPackageMode("online")

	if err := installer.installRKE2UsingScript(conn, "server", true); err != nil {
		t.Fatalf("installRKE2UsingScript() error = %v, want nil", err)
	}

	if !containsCommandSubstring(conn.commands, "INSTALL_RKE2_ARTIFACT_URL='https://pkg.rainbond.com/rke2/releases/download' sh /tmp/rke2-install.sh") {
		t.Fatalf("commands=%v, want online install command with INSTALL_RKE2_ARTIFACT_URL", conn.commands)
	}
	if containsCommandSubstring(conn.commands, "INSTALL_RKE2_ARTIFACT_PATH=") {
		t.Fatalf("commands=%v, did not want offline artifact path in online mode", conn.commands)
	}
}

func TestInstallRKE2UsingScriptUsesOfflineArtifactsInOfflineMode(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "master1",
		responses: map[string][]scriptedResponse{
			"uname -m": {
				{stdout: "amd64\n"},
			},
		},
	}

	installer := NewInstaller("v1.30.4+rke2r1", "token")
	installer.SetPackageMode("offline")

	if err := installer.installRKE2UsingScript(conn, "server", true); err != nil {
		t.Fatalf("installRKE2UsingScript() error = %v, want nil", err)
	}

	if !containsCommandSubstring(conn.commands, "INSTALL_RKE2_ARTIFACT_PATH=/tmp/rke2-artifacts") {
		t.Fatalf("commands=%v, want offline artifact path command", conn.commands)
	}
}

func TestInstallRKE2UsingScriptUploadsImagesOnlyForFirstServerInOfflineMode(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "master1",
		responses: map[string][]scriptedResponse{
			"uname -m": {
				{stdout: "amd64\n"},
			},
		},
	}

	installer := NewInstaller("v1.30.4+rke2r1", "token")
	installer.SetPackageMode("offline")

	if err := installer.installRKE2UsingScript(conn, "server", true); err != nil {
		t.Fatalf("installRKE2UsingScript() error = %v, want nil", err)
	}

	for _, want := range []string{
		"/tmp/rke2-artifacts/rke2-images.linux-amd64.tar.zst -> /tmp/rke2-artifacts/rke2-images.linux-amd64.tar.zst",
		"/tmp/rke2-artifacts/rainbond-images-amd64.tar.zst -> /tmp/rke2-artifacts/rainbond-images-amd64.tar.zst",
	} {
		if !containsUpload(conn.uploads, want) {
			t.Fatalf("uploads=%v, want %q", conn.uploads, want)
		}
	}
}

func TestInstallRKE2UsingScriptSkipsImageUploadsForAdditionalNodeInOfflineMode(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "worker1",
		responses: map[string][]scriptedResponse{
			"uname -m": {
				{stdout: "amd64\n"},
			},
		},
	}

	installer := NewInstaller("v1.30.4+rke2r1", "token")
	installer.SetPackageMode("offline")

	if err := installer.installRKE2UsingScript(conn, "agent", false); err != nil {
		t.Fatalf("installRKE2UsingScript() error = %v, want nil", err)
	}

	for _, unwanted := range []string{
		"rke2-images.linux-amd64.tar.zst",
		"rainbond-images-amd64.tar.zst",
	} {
		if containsUploadSubstring(conn.uploads, unwanted) {
			t.Fatalf("uploads=%v, did not want image upload containing %q", conn.uploads, unwanted)
		}
	}

	for _, want := range []string{
		"/tmp/rke2-artifacts/rke2.linux-amd64.tar.gz -> /tmp/rke2-artifacts/rke2.linux-amd64.tar.gz",
		"/tmp/rke2-artifacts/sha256sum-amd64.txt -> /tmp/rke2-artifacts/sha256sum-amd64.txt",
		"/tmp/rke2-artifacts/install.sh -> /tmp/rke2-artifacts/install.sh",
	} {
		if !containsUpload(conn.uploads, want) {
			t.Fatalf("uploads=%v, want %q", conn.uploads, want)
		}
	}
}

func containsCommandSubstring(commands []string, want string) bool {
	for _, cmd := range commands {
		if strings.Contains(cmd, want) {
			return true
		}
	}
	return false
}

func containsUpload(uploads []string, want string) bool {
	for _, upload := range uploads {
		if upload == want {
			return true
		}
	}
	return false
}

func containsUploadSubstring(uploads []string, want string) bool {
	for _, upload := range uploads {
		if strings.Contains(upload, want) {
			return true
		}
	}
	return false
}
