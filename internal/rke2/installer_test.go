package rke2

import (
	"errors"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
	"os"
	"path/filepath"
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
	local     bool
	responses map[string][]scriptedResponse
	commands  []string
	uploads   []string
	writes    map[string]string
	writeErr  error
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
	if s.writeErr != nil {
		return s.writeErr
	}
	if s.writes == nil {
		s.writes = make(map[string]string)
	}
	s.writes[path] = content
	return nil
}

func (s *scriptedConnection) ReadFile(path string) (string, error) {
	return "", nil
}

func (s *scriptedConnection) GetHost() string {
	return s.host
}

func (s *scriptedConnection) IsLocal() bool {
	return s.local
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

func TestWaitServerReadyWithReporterAllowsDeferredSystemAddons(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "master1",
		responses: map[string][]scriptedResponse{
			"systemctl is-active rke2-server": {
				{stdout: "active\n"},
				{stdout: "active\n"},
				{stdout: "active\n"},
			},
			"test -f /etc/rancher/rke2/rke2.yaml": {
				{stdout: "yes\n"},
				{stdout: "yes\n"},
				{stdout: "yes\n"},
			},
			"grep -q ':9345 '": {
				{stdout: "yes\n"},
				{stdout: "yes\n"},
				{stdout: "yes\n"},
			},
			"grep -q ':6443 '": {
				{stdout: "yes\n"},
				{stdout: "yes\n"},
				{stdout: "yes\n"},
			},
			"/var/lib/rancher/rke2/bin/kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get nodes --no-headers": {
				{stdout: "master1 Ready control-plane 1m v1.30.0\n"},
				{stdout: "master1 Ready control-plane 1m v1.30.0\n"},
				{stdout: "master1 Ready control-plane 1m v1.30.0\n"},
			},
			"/var/lib/rancher/rke2/bin/kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get pods -n kube-system --no-headers": {
				{stdout: "coredns-abc 1/1 Running 0 1m\nhelm-install-rke2-metrics-server-5vqp7 0/1 Pending 0 1m\nhelm-install-rke2-snapshot-controller-rn48w 0/1 Pending 0 1m\nrke2-coredns-rke2-coredns-autoscaler-abc 0/1 Pending 0 1m\n"},
				{stdout: "coredns-abc 1/1 Running 0 1m\nhelm-install-rke2-metrics-server-5vqp7 0/1 Pending 0 1m\nhelm-install-rke2-snapshot-controller-rn48w 0/1 Pending 0 1m\nrke2-coredns-rke2-coredns-autoscaler-abc 0/1 Pending 0 1m\n"},
				{stdout: "coredns-abc 1/1 Running 0 1m\nhelm-install-rke2-metrics-server-5vqp7 0/1 Pending 0 1m\nhelm-install-rke2-snapshot-controller-rn48w 0/1 Pending 0 1m\nrke2-coredns-rke2-coredns-autoscaler-abc 0/1 Pending 0 1m\n"},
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
	installer := NewInstaller("v1.30.0", "token")
	installer.SetAllowDeferredSystemAddons(true)
	err := installer.waitServerReadyWithReporter(
		conn,
		diagnostics.Context{Role: diagnostics.RoleServer, Host: "master1", StepTitle: "Install first server"},
		3*time.Second,
		time.Millisecond,
		func(msg string) {
			outputs = append(outputs, msg)
		},
	)
	if err != nil {
		t.Fatalf("waitServerReadyWithReporter() error = %v", err)
	}

	joined := strings.Join(outputs, "\n")
	if !strings.Contains(joined, "success: [master1] RKE2 server is ready") {
		t.Fatalf("got output=%q, want success with deferred addons pending", joined)
	}
}

func TestInstallRKE2UsingScriptUsesOnlineCommandInOnlineMode(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	conn := &scriptedConnection{
		host:      "master1",
		local:     true,
		responses: map[string][]scriptedResponse{},
	}

	stagingDir := t.TempDir()
	arch := detectLocalArch()
	for _, name := range []string{
		"rke2-images.linux-" + arch + ".tar.zst",
		"rainbond-images-" + arch + ".tar.zst",
	} {
		if err := os.WriteFile(filepath.Join(stagingDir, name), []byte("stub"), 0644); err != nil {
			t.Fatalf("WriteFile(%s) error = %v", name, err)
		}
	}

	installer := NewInstallerWithMirror("v1.30.4+rke2r1", "token", RKE2BinaryURLCN)
	installer.SetPackageMode("online")
	installer.SetRainbondVersion(version.RainbondVersion)
	installer.SetOnlineBootstrapDir(stagingDir)

	if err := installer.installRKE2UsingScript(conn, "server", true); err != nil {
		t.Fatalf("installRKE2UsingScript() error = %v, want nil", err)
	}

	for _, want := range []string{
		"mkdir -p /var/lib/rancher/rke2/agent/images",
		"cp " + filepath.Join(stagingDir, "rke2-images.linux-"+arch+".tar.zst") + " /var/lib/rancher/rke2/agent/images/rke2-images.linux-" + arch + ".tar.zst",
		"cp " + filepath.Join(stagingDir, "rainbond-images-"+arch+".tar.zst") + " /var/lib/rancher/rke2/agent/images/rainbond-images-" + arch + ".tar.zst",
	} {
		if !containsCommandSubstring(conn.commands, want) {
			t.Fatalf("commands=%v, want %q", conn.commands, want)
		}
	}

	if !containsCommandSubstring(conn.commands, "INSTALL_RKE2_ARTIFACT_URL='https://pkg.rainbond.com/rke2/releases/download' sh /tmp/rke2-install.sh") {
		t.Fatalf("commands=%v, want online install command with INSTALL_RKE2_ARTIFACT_URL", conn.commands)
	}
	if !containsCommandSubstring(conn.commands, "INSTALL_RKE2_METHOD='tar' INSTALL_RKE2_TYPE='server'") {
		t.Fatalf("commands=%v, want online install command to force tar installation", conn.commands)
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
	if !containsCommandSubstring(conn.commands, "INSTALL_RKE2_METHOD='tar' INSTALL_RKE2_TYPE='server'") {
		t.Fatalf("commands=%v, want offline install command to force tar installation", conn.commands)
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

func TestPrepareLocalMultiArchCopiesCompleteArtifactSet(t *testing.T) {
	logger.InitForTest()

	sourceDir := t.TempDir()
	artifactsDir := t.TempDir()
	want := []string{
		"install.sh",
		"rke2.linux-amd64.tar.gz",
		"sha256sum-amd64.txt",
		"rke2.linux-arm64.tar.gz",
		"sha256sum-arm64.txt",
		"rke2-images-multiarch.tar.zst",
		"rke2-runtime-bootstrap-amd64.tar.zst",
		"rke2-runtime-bootstrap-arm64.tar.zst",
		"rainbond-images-multiarch.tar.zst",
	}
	for _, name := range want {
		if err := os.WriteFile(filepath.Join(sourceDir, name), []byte(name), 0644); err != nil {
			t.Fatalf("write fixture %s: %v", name, err)
		}
	}

	installer := NewInstaller("v1.30.4+rke2r1", "token")
	installer.SetMultiArch(true)
	installer.offlinePackagesDir = sourceDir
	installer.artifactsDir = artifactsDir

	if err := installer.PrepareLocal(); err != nil {
		t.Fatalf("PrepareLocal() error = %v", err)
	}
	for _, name := range want {
		if _, err := os.Stat(filepath.Join(artifactsDir, name)); err != nil {
			t.Fatalf("prepared artifact %s: %v", name, err)
		}
	}
}

func TestInstallRKE2UsingScriptStagesMultiArchImagesOnRemoteBootstrap(t *testing.T) {
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "master1",
		responses: map[string][]scriptedResponse{
			"uname -m": {{stdout: "x86_64\n"}},
		},
	}
	installer := NewInstaller("v1.30.4+rke2r1", "token")
	installer.SetPackageMode("offline")
	installer.SetMultiArch(true)

	if err := installer.installRKE2UsingScript(conn, "server", true); err != nil {
		t.Fatalf("installRKE2UsingScript() error = %v", err)
	}

	for _, want := range []string{
		"/tmp/rke2-artifacts/rke2.linux-amd64.tar.gz -> /tmp/rke2-artifacts/rke2.linux-amd64.tar.gz",
		"/tmp/rke2-artifacts/sha256sum-amd64.txt -> /tmp/rke2-artifacts/sha256sum-amd64.txt",
		"/tmp/rke2-artifacts/install.sh -> /tmp/rke2-artifacts/install.sh",
		"/tmp/rke2-artifacts/rke2-images-multiarch.tar.zst -> /var/lib/rancher/rke2/agent/images/rke2-images-multiarch.tar.zst",
		"/tmp/rke2-artifacts/rke2-runtime-bootstrap-amd64.tar.zst -> /var/lib/rancher/rke2/agent/images/rke2-runtime-bootstrap-amd64.tar.zst",
		"/tmp/rke2-artifacts/rainbond-images-multiarch.tar.zst -> /var/lib/rancher/rke2/agent/images/rainbond-images-multiarch.tar.zst",
	} {
		if !containsUpload(conn.uploads, want) {
			t.Fatalf("uploads = %v, want %q", conn.uploads, want)
		}
	}
	for _, unwanted := range []string{"rke2-images.linux-amd64", "rainbond-images-amd64"} {
		if containsUploadSubstring(conn.uploads, unwanted) {
			t.Fatalf("uploads = %v, did not want %q", conn.uploads, unwanted)
		}
	}
}

func TestInstallRKE2UsingScriptStagesSingleArchCalicoImageOnRemoteBootstrap(t *testing.T) {
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "master1",
		responses: map[string][]scriptedResponse{
			"uname -m": {{stdout: "x86_64\n"}},
		},
	}
	installer := NewInstaller("v1.30.4+rke2r1", "token")
	installer.SetPackageMode("offline")
	installer.serverConfig.CNI = "calico"

	if err := installer.installRKE2UsingScript(conn, "server", true); err != nil {
		t.Fatalf("installRKE2UsingScript() error = %v", err)
	}

	want := "/tmp/rke2-artifacts/rke2-images-calico.linux-amd64.tar.zst -> /tmp/rke2-artifacts/rke2-images-calico.linux-amd64.tar.zst"
	if !containsUpload(conn.uploads, want) {
		t.Fatalf("uploads = %v, want %q", conn.uploads, want)
	}
}

func TestInstallRKE2UsingScriptStagesMultiArchCalicoImageOnRemoteBootstrap(t *testing.T) {
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "master1",
		responses: map[string][]scriptedResponse{
			"uname -m": {{stdout: "x86_64\n"}},
		},
	}
	installer := NewInstaller("v1.30.4+rke2r1", "token")
	installer.SetPackageMode("offline")
	installer.SetMultiArch(true)
	installer.serverConfig.CNI = "calico"

	if err := installer.installRKE2UsingScript(conn, "server", true); err != nil {
		t.Fatalf("installRKE2UsingScript() error = %v", err)
	}

	want := "/tmp/rke2-artifacts/rke2-images-calico-multiarch.tar.zst -> /var/lib/rancher/rke2/agent/images/rke2-images-calico-multiarch.tar.zst"
	if !containsUpload(conn.uploads, want) {
		t.Fatalf("uploads = %v, want %q", conn.uploads, want)
	}
}

func TestInstallRKE2UsingScriptStagesMultiArchImagesOnLocalBootstrap(t *testing.T) {
	logger.InitForTest()

	conn := &scriptedConnection{host: "master1", local: true, responses: map[string][]scriptedResponse{}}
	installer := NewInstaller("v1.30.4+rke2r1", "token")
	installer.SetPackageMode("offline")
	installer.SetMultiArch(true)

	if err := installer.installRKE2UsingScript(conn, "server", true); err != nil {
		t.Fatalf("installRKE2UsingScript() error = %v", err)
	}
	for _, name := range []string{
		"rke2-images-multiarch.tar.zst",
		bootstrapRuntimeArchive(detectLocalArch()),
		"rainbond-images-multiarch.tar.zst",
	} {
		want := "cp /tmp/rke2-artifacts/" + name + " /var/lib/rancher/rke2/agent/images/" + name
		if !containsCommandSubstring(conn.commands, want) {
			t.Fatalf("commands = %v, want %q", conn.commands, want)
		}
	}
}

func TestUploadServerConfigSetsArchitectureRuntimeOnlyOnMultiArchBootstrap(t *testing.T) {
	tests := []struct {
		name          string
		multiArch     bool
		bootstrap     bool
		machineArch   string
		wantRuntime   string
		wantArchProbe bool
	}{
		{
			name:          "amd64 multiarch bootstrap",
			multiArch:     true,
			bootstrap:     true,
			machineArch:   "x86_64",
			wantRuntime:   "docker.io/rancher/rke2-runtime:v1.30.4-rke2r1-bootstrap-amd64",
			wantArchProbe: true,
		},
		{
			name:          "arm64 multiarch bootstrap",
			multiArch:     true,
			bootstrap:     true,
			machineArch:   "aarch64",
			wantRuntime:   "docker.io/rancher/rke2-runtime:v1.30.4-rke2r1-bootstrap-arm64",
			wantArchProbe: true,
		},
		{
			name:        "additional multiarch server",
			multiArch:   true,
			machineArch: "x86_64",
		},
		{
			name:      "single architecture bootstrap",
			bootstrap: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := &scriptedConnection{
				host:      "server-1",
				responses: map[string][]scriptedResponse{},
			}
			if tt.machineArch != "" {
				conn.responses["uname -m"] = []scriptedResponse{{stdout: tt.machineArch + "\n"}}
			}

			installer := NewInstaller("v1.30.4+rke2r1", "token")
			installer.SetMultiArch(tt.multiArch)
			if err := installer.uploadServerConfig(conn, tt.bootstrap, "server-1", "10.0.0.10", "10.0.0.10"); err != nil {
				t.Fatalf("uploadServerConfig() error = %v", err)
			}

			config := conn.writes["/tmp/rke2-server-config.yaml"]
			if tt.wantRuntime != "" {
				want := `runtime-image: "` + tt.wantRuntime + `"`
				if !strings.Contains(config, want) {
					t.Fatalf("config = %q, want %q", config, want)
				}
			} else if strings.Contains(config, "runtime-image:") {
				t.Fatalf("config = %q, did not want runtime-image", config)
			}
			if got := containsCommandSubstring(conn.commands, "uname -m"); got != tt.wantArchProbe {
				t.Fatalf("architecture probe = %t, want %t; commands=%v", got, tt.wantArchProbe, conn.commands)
			}
		})
	}
}

func TestInstallRKE2UsingScriptMultiArchAdditionalARMNodeGetsOnlyNativeArtifacts(t *testing.T) {
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "worker-arm",
		responses: map[string][]scriptedResponse{
			"uname -m": {{stdout: "aarch64\n"}},
		},
	}
	installer := NewInstaller("v1.30.4+rke2r1", "token")
	installer.SetPackageMode("offline")
	installer.SetMultiArch(true)

	if err := installer.installRKE2UsingScript(conn, "agent", false); err != nil {
		t.Fatalf("installRKE2UsingScript() error = %v", err)
	}
	for _, want := range []string{
		"/tmp/rke2-artifacts/rke2.linux-arm64.tar.gz -> /tmp/rke2-artifacts/rke2.linux-arm64.tar.gz",
		"/tmp/rke2-artifacts/sha256sum-arm64.txt -> /tmp/rke2-artifacts/sha256sum-arm64.txt",
	} {
		if !containsUpload(conn.uploads, want) {
			t.Fatalf("uploads = %v, want %q", conn.uploads, want)
		}
	}
	if containsUploadSubstring(conn.uploads, "images-multiarch") {
		t.Fatalf("uploads = %v, did not want bootstrap image uploads", conn.uploads)
	}
}

func TestInstallRKE2UsingScriptSkipsSelfUploadForLocalBootstrapNode(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	conn := &scriptedConnection{
		host:      "node-1",
		local:     true,
		responses: map[string][]scriptedResponse{},
	}

	installer := NewInstaller("v1.30.4+rke2r1", "token")
	installer.SetPackageMode("offline")

	if err := installer.installRKE2UsingScript(conn, "server", true); err != nil {
		t.Fatalf("installRKE2UsingScript() error = %v, want nil", err)
	}

	if len(conn.uploads) != 0 {
		t.Fatalf("uploads=%v, want no uploads for local bootstrap node", conn.uploads)
	}
	if !containsCommandSubstring(conn.commands, "INSTALL_RKE2_ARTIFACT_PATH=/tmp/rke2-artifacts") {
		t.Fatalf("commands=%v, want offline artifact path command", conn.commands)
	}
}

func TestUploadBootstrapCalicoNodeAddressConfigWritesConfig(t *testing.T) {
	logger.InitForTest()

	conn := &scriptedConnection{host: "master1"}
	installer := NewInstallerWithMirror("v1.30.4+rke2r1", "token", RKE2BinaryURLCN)
	installer.serverConfig.CNI = "calico"

	if err := installer.uploadBootstrapCalicoNodeAddressConfig(conn, true); err != nil {
		t.Fatalf("uploadBootstrapCalicoNodeAddressConfig() error = %v, want nil", err)
	}

	config, ok := conn.writes["/tmp/rke2-calico-config.yaml"]
	if !ok {
		t.Fatalf("writes = %#v, want Calico HelmChartConfig", conn.writes)
	}
	if !strings.Contains(config, "kubernetes: NodeInternalIP") {
		t.Fatalf("Calico HelmChartConfig = %q, want NodeInternalIP autodetection", config)
	}
	if !containsCommandSubstring(conn.commands, "mv /tmp/rke2-calico-config.yaml /var/lib/rancher/rke2/server/manifests/rke2-calico-config.yaml") {
		t.Fatalf("commands = %v, want Calico HelmChartConfig moved into RKE2 manifests", conn.commands)
	}
}

func TestInstallServerWritesCalicoNodeAddressConfigWhenServerIsAlreadyRunning(t *testing.T) {
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "master1",
		responses: map[string][]scriptedResponse{
			"rke2 --version 2>/dev/null | head -1": {{stdout: "rke2 version v1.30.4+rke2r1\n"}},
			"systemctl is-active rke2-server":      {{stdout: "active\n"}},
		},
	}
	installer := NewInstallerWithMirror("v1.30.4+rke2r1", "token", RKE2BinaryURLCN)
	installer.SetPackageMode("online")
	installer.serverConfig.CNI = "calico"

	if err := installer.InstallServer(conn, true, "master1", "192.168.1.10", "192.168.1.10"); err != nil {
		t.Fatalf("InstallServer() error = %v, want nil", err)
	}
	if _, ok := conn.writes["/tmp/rke2-calico-config.yaml"]; !ok {
		t.Fatalf("writes = %#v, want Calico HelmChartConfig for running server", conn.writes)
	}
	if containsCommandSubstring(conn.commands, "INSTALL_RKE2_TYPE='server'") {
		t.Fatalf("commands = %v, did not want RKE2 reinstall", conn.commands)
	}
}

func TestInstallServerSkipsCalicoNodeAddressConfigForOtherCNIs(t *testing.T) {
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "master1",
		responses: map[string][]scriptedResponse{
			"which rke2 2>/dev/null": {{err: errors.New("not found")}},
		},
	}
	installer := NewInstallerWithMirror("v1.30.4+rke2r1", "token", RKE2BinaryURLCN)
	installer.SetPackageMode("online")

	if err := installer.InstallServer(conn, false, "master1", "192.168.1.10", "192.168.1.10"); err != nil {
		t.Fatalf("InstallServer() error = %v, want nil", err)
	}
	if _, ok := conn.writes["/tmp/rke2-calico-config.yaml"]; ok {
		t.Fatalf("writes = %#v, did not want Calico HelmChartConfig for Canal", conn.writes)
	}
}

func TestInstallServerUnmasksServerServiceBeforeEnable(t *testing.T) {
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "master1",
		responses: map[string][]scriptedResponse{
			"which rke2 2>/dev/null": {{err: errors.New("not found")}},
		},
	}
	installer := NewInstallerWithMirror("v1.30.4+rke2r1", "token", RKE2BinaryURLCN)
	installer.SetPackageMode("online")

	if err := installer.InstallServer(conn, false, "master1", "192.168.1.10", "192.168.1.10"); err != nil {
		t.Fatalf("InstallServer() error = %v, want nil", err)
	}
	if !containsCommandSubstring(conn.commands, "systemctl unmask rke2-server && systemctl enable rke2-server") {
		t.Fatalf("commands=%v, want rke2-server unmasked before enable", conn.commands)
	}
}

func TestUploadBootstrapCalicoNodeAddressConfigSkipsNonBootstrapServer(t *testing.T) {
	conn := &scriptedConnection{host: "master2"}
	installer := NewInstallerWithMirror("v1.30.4+rke2r1", "token", RKE2BinaryURLCN)
	installer.serverConfig.CNI = "calico"

	if err := installer.uploadBootstrapCalicoNodeAddressConfig(conn, false); err != nil {
		t.Fatalf("uploadBootstrapCalicoNodeAddressConfig() error = %v, want nil", err)
	}
	if _, ok := conn.writes["/tmp/rke2-calico-config.yaml"]; ok {
		t.Fatalf("writes = %#v, did not want Calico HelmChartConfig on non-bootstrap server", conn.writes)
	}
}

func TestUploadCalicoNodeAddressConfigReportsWriteFailure(t *testing.T) {
	conn := &scriptedConnection{
		host:     "master1",
		writeErr: errors.New("disk is read-only"),
	}
	installer := NewInstaller("v1.30.4+rke2r1", "token")
	installer.serverConfig.CNI = "calico"

	err := installer.uploadCalicoNodeAddressConfig(conn)
	if err == nil || !strings.Contains(err.Error(), "failed to write Calico node address config") {
		t.Fatalf("uploadCalicoNodeAddressConfig() error = %v, want write failure", err)
	}
}

func TestUploadCalicoNodeAddressConfigSkipsNonCalicoCNI(t *testing.T) {
	conn := &scriptedConnection{host: "master1"}
	installer := NewInstaller("v1.30.4+rke2r1", "token")

	if err := installer.uploadCalicoNodeAddressConfig(conn); err != nil {
		t.Fatalf("uploadCalicoNodeAddressConfig() error = %v, want nil", err)
	}
	if len(conn.writes) != 0 {
		t.Fatalf("writes = %#v, did not want Calico HelmChartConfig for Canal", conn.writes)
	}
}

func TestUploadCalicoNodeAddressConfigReportsMoveFailure(t *testing.T) {
	conn := &scriptedConnection{
		host: "master1",
		responses: map[string][]scriptedResponse{
			"mv /tmp/rke2-calico-config.yaml": {{err: errors.New("permission denied")}},
		},
	}
	installer := NewInstaller("v1.30.4+rke2r1", "token")
	installer.serverConfig.CNI = "calico"

	err := installer.uploadCalicoNodeAddressConfig(conn)
	if err == nil || !strings.Contains(err.Error(), "failed to move Calico node address config") {
		t.Fatalf("uploadCalicoNodeAddressConfig() error = %v, want move failure", err)
	}
}

func TestInstallAgentWaitsForAgentServiceToBecomeActive(t *testing.T) {
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "worker1",
		responses: map[string][]scriptedResponse{
			"systemctl is-active rke2-server": {
				{stdout: "inactive\n"},
			},
			"which rke2 2>/dev/null": {
				{err: errors.New("not found")},
			},
			"systemctl is-active rke2-agent": {
				{stdout: "inactive\n"},
				{stdout: "active\n"},
			},
			"systemctl status rke2-agent --no-pager -l": {
				{stdout: "Active: active (running)\n"},
			},
			"journalctl -u rke2-agent -n 200 --no-pager": {
				{stdout: "startup ok\n"},
			},
		},
	}

	installer := NewInstallerWithMirror("v1.30.4+rke2r1", "token", RKE2BinaryURLCN)
	installer.SetPackageMode("online")

	if err := installer.InstallAgent(conn, "https://server:9345", "worker1", "10.0.0.11", "10.0.0.11"); err != nil {
		t.Fatalf("InstallAgent() error = %v", err)
	}

	if !containsCommandSubstring(conn.commands, "systemctl is-active rke2-agent") {
		t.Fatalf("commands=%v, want agent service readiness check", conn.commands)
	}
}

func TestInstallAgentMasksServerServiceAfterInstall(t *testing.T) {
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "worker1",
		responses: map[string][]scriptedResponse{
			"systemctl is-active rke2-server": {
				{stdout: "inactive\n"},
			},
			"which rke2 2>/dev/null": {
				{err: errors.New("not found")},
			},
			"systemctl is-active rke2-agent": {
				{stdout: "active\n"},
			},
		},
	}

	installer := NewInstallerWithMirror("v1.30.4+rke2r1", "token", RKE2BinaryURLCN)
	installer.SetPackageMode("online")

	if err := installer.InstallAgent(conn, "https://server:9345", "worker1", "10.0.0.11", "10.0.0.11"); err != nil {
		t.Fatalf("InstallAgent() error = %v", err)
	}

	for _, want := range []string{
		"systemctl disable rke2-server 2>/dev/null || true",
		"systemctl mask --force rke2-server",
		"systemctl daemon-reload",
	} {
		if !containsCommandSubstring(conn.commands, want) {
			t.Fatalf("commands=%v, want %q", conn.commands, want)
		}
	}
}

func TestInstallAgentMasksServerServiceWhenAgentAlreadyRunning(t *testing.T) {
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "worker1",
		responses: map[string][]scriptedResponse{
			"systemctl is-active rke2-server": {
				{stdout: "inactive\n"},
			},
			"which rke2 2>/dev/null": {
				{},
			},
			"rke2 --version 2>/dev/null | head -1": {
				{stdout: "rke2 version v1.30.4+rke2r1 (abcdef)\n"},
			},
			"systemctl is-active rke2-agent": {
				{stdout: "active\n"},
			},
		},
	}

	installer := NewInstallerWithMirror("v1.30.4+rke2r1", "token", RKE2BinaryURLCN)
	installer.SetPackageMode("online")

	if err := installer.InstallAgent(conn, "https://server:9345", "worker1", "10.0.0.11", "10.0.0.11"); err != nil {
		t.Fatalf("InstallAgent() error = %v", err)
	}

	if containsCommandSubstring(conn.commands, "INSTALL_RKE2_TYPE='agent'") {
		t.Fatalf("commands=%v, did not want reinstall when agent is already running", conn.commands)
	}
	if !containsCommandSubstring(conn.commands, "systemctl mask --force rke2-server") {
		t.Fatalf("commands=%v, want rke2-server to be masked even when agent is already running", conn.commands)
	}
}

func TestInstallAgentRefusesWhenServerServiceIsActive(t *testing.T) {
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "worker1",
		responses: map[string][]scriptedResponse{
			"systemctl is-active rke2-server": {
				{stdout: "active\n"},
			},
		},
	}

	installer := NewInstallerWithMirror("v1.30.4+rke2r1", "token", RKE2BinaryURLCN)
	installer.SetPackageMode("online")

	err := installer.InstallAgent(conn, "https://server:9345", "worker1", "10.0.0.11", "10.0.0.11")
	if err == nil {
		t.Fatal("InstallAgent() error = nil, want active server service rejection")
	}
	if !strings.Contains(err.Error(), "rke2-server is active") {
		t.Fatalf("InstallAgent() error = %v, want rke2-server active message", err)
	}
	if containsCommandSubstring(conn.commands, "INSTALL_RKE2_TYPE='agent'") {
		t.Fatalf("commands=%v, did not want agent install after active server detection", conn.commands)
	}
}

func TestInstallAgentContinuesWhenInitialServiceWaitTimesOut(t *testing.T) {
	logger.InitForTest()

	conn := &scriptedConnection{
		host: "worker1",
		responses: map[string][]scriptedResponse{
			"systemctl is-active rke2-server": {
				{stdout: "inactive\n"},
			},
			"which rke2 2>/dev/null": {
				{err: errors.New("not found")},
			},
		},
	}

	originalWait := waitForAgentServiceReadyStep
	defer func() {
		waitForAgentServiceReadyStep = originalWait
	}()

	waitCalls := 0
	waitForAgentServiceReadyStep = func(conn Connection, nodeName, address string, timeout int) error {
		waitCalls++
		return errors.New("timeout waiting for rke2-agent service to become active")
	}

	installer := NewInstallerWithMirror("v1.30.4+rke2r1", "token", RKE2BinaryURLCN)
	installer.SetPackageMode("online")

	if err := installer.InstallAgent(conn, "https://server:9345", "worker1", "10.0.0.11", "10.0.0.11"); err != nil {
		t.Fatalf("InstallAgent() error = %v, want nil when the initial service wait only times out", err)
	}
	if waitCalls != 1 {
		t.Fatalf("waitCalls = %d, want 1", waitCalls)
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
