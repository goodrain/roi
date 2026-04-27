package sourcebuild

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

func TestCheckChaosNodePrerequisitesReturnsErrorWhenZstdMissing(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	service, chaosNodes, manager := newTestService(t)
	manager.connections["chaos-1"].results["command -v zstd >/dev/null 2>&1"] = commandResult{
		err: fmt.Errorf("exit status 1"),
	}

	err := service.checkChaosNodePrerequisites(chaosNodes)
	if err == nil {
		t.Fatal("checkChaosNodePrerequisites() error = nil, want zstd prerequisite error")
	}
	if !strings.Contains(err.Error(), "chaos-1") || !strings.Contains(err.Error(), "zstd") {
		t.Fatalf("checkChaosNodePrerequisites() error = %q, want node name and zstd hint", err)
	}
}

func TestSetupCNBExtractsPackageUsingZstdPipeline(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	service, chaosNodes, manager := newTestService(t)

	tempDir := t.TempDir()
	offlineDir := filepath.Join(tempDir, "offline-packages")
	if err := os.MkdirAll(offlineDir, 0755); err != nil {
		t.Fatalf("mkdir offline-packages: %v", err)
	}
	packagePath := filepath.Join(offlineDir, "cnb-packages-amd64.tar.zst")
	if err := os.WriteFile(packagePath, []byte("fixture"), 0644); err != nil {
		t.Fatalf("write cnb package: %v", err)
	}

	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	t.Cleanup(func() {
		if chdirErr := os.Chdir(wd); chdirErr != nil {
			t.Fatalf("restore cwd: %v", chdirErr)
		}
	})
	if err := os.Chdir(tempDir); err != nil {
		t.Fatalf("Chdir(%s): %v", tempDir, err)
	}

	conn := manager.connections["chaos-1"]
	conn.results["cat /opt/rainbond/grdata/cnb/BP_DEPENDENCY_MIRROR 2>/dev/null"] = commandResult{}
	conn.results["stat -c %s /tmp/cnb-packages.tar.zst 2>/dev/null || echo 0"] = commandResult{stdout: "0\n"}

	if err := service.setupCNB(chaosNodes); err != nil {
		t.Fatalf("setupCNB() error = %v", err)
	}

	wantCmd := "mkdir -p /opt/rainbond/grdata/cnb && zstd -d -c /tmp/cnb-packages.tar.zst | tar -xf - -C /opt/rainbond/grdata/cnb"
	if !containsCommand(conn.commands, wantCmd) {
		t.Fatalf("setupCNB() commands = %v, want %q", conn.commands, wantCmd)
	}
}

func TestLoadCNBImagesImportsWithoutUnpack(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	service, chaosNodes, manager := newTestService(t)
	conn := manager.connections["chaos-1"]

	if err := service.loadCNBImages(chaosNodes); err != nil {
		t.Fatalf("loadCNBImages() error = %v", err)
	}

	wantCmd := "/var/lib/rancher/rke2/bin/ctr -a /run/k3s/containerd/containerd.sock -n k8s.io images import --no-unpack - 2>&1"
	if !containsCommandSubstring(conn.commands, wantCmd) {
		t.Fatalf("loadCNBImages() commands = %v, want substring %q", conn.commands, wantCmd)
	}
}

func TestLoadCNBImagesPushesToExternalRegistryWhenConfigured(t *testing.T) {
	t.Parallel()
	logger.InitForTest()

	service, chaosNodes, manager := newTestService(t)
	service.config.Cluster.Registry.External = v1alpha1.ExternalRegistryConfig{
		Enabled:   true,
		Domain:    "registry.example.com:5000",
		Namespace: "rainbond",
		Username:  "registry-user",
		Password:  "registry-pass",
		Scheme:    "http",
	}
	conn := manager.connections["chaos-1"]

	if err := service.loadCNBImages(chaosNodes); err != nil {
		t.Fatalf("loadCNBImages() error = %v", err)
	}

	wantCheck := "curl -s -o /dev/null -w '%{http_code}' --user registry-user:registry-pass http://registry.example.com:5000/v2/rainbond/ubuntu-noble-builder/manifests/0.0.98 2>/dev/null"
	if !containsCommand(conn.commands, wantCheck) {
		t.Fatalf("loadCNBImages() commands = %v, want registry check %q", conn.commands, wantCheck)
	}

	wantTag := "/var/lib/rancher/rke2/bin/ctr -a /run/k3s/containerd/containerd.sock -n k8s.io images tag registry.cn-hangzhou.aliyuncs.com/goodrain/ubuntu-noble-builder:0.0.98 registry.example.com:5000/rainbond/ubuntu-noble-builder:0.0.98"
	if !containsCommand(conn.commands, wantTag) {
		t.Fatalf("loadCNBImages() commands = %v, want tag %q", conn.commands, wantTag)
	}

	wantPush := "/var/lib/rancher/rke2/bin/ctr -a /run/k3s/containerd/containerd.sock -n k8s.io images push --plain-http --user registry-user:registry-pass registry.example.com:5000/rainbond/ubuntu-noble-builder:0.0.98 2>&1"
	if !containsCommand(conn.commands, wantPush) {
		t.Fatalf("loadCNBImages() commands = %v, want push %q", conn.commands, wantPush)
	}
}

func newTestService(t *testing.T) (*Service, []*v1alpha1.HostConfig, *fakeSSHManager) {
	t.Helper()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{
				Name:            "chaos-1",
				Address:         "10.0.0.10",
				InternalAddress: "10.0.0.10",
				User:            "root",
				Password:        "secret",
			},
		},
		RoleGroups: v1alpha1.RoleGroups{
			RbdChaos: []string{"chaos-1"},
		},
	}

	service := NewService(&Config{
		Cluster: cluster,
		Arch:    "amd64",
	})
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"chaos-1": newFakeSSHConnection(),
		},
	}
	service.sshManager = manager

	return service, cluster.GetChaosHosts(), manager
}

func containsCommand(commands []string, target string) bool {
	for _, cmd := range commands {
		if cmd == target {
			return true
		}
	}
	return false
}

func containsCommandSubstring(commands []string, target string) bool {
	for _, cmd := range commands {
		if strings.Contains(cmd, target) {
			return true
		}
	}
	return false
}

type fakeSSHManager struct {
	connections map[string]*fakeSSHConnection
}

func (m *fakeSSHManager) Connect(host *v1alpha1.HostConfig) (scope.SSHConnection, error) {
	conn, ok := m.connections[host.Name]
	if !ok {
		return nil, fmt.Errorf("unexpected host: %s", host.Name)
	}
	return conn, nil
}

func (m *fakeSSHManager) Close() error {
	return nil
}

type fakeSSHConnection struct {
	commands []string
	uploads  [][2]string
	results  map[string]commandResult
}

type commandResult struct {
	stdout string
	stderr string
	err    error
}

func newFakeSSHConnection() *fakeSSHConnection {
	return &fakeSSHConnection{
		results: make(map[string]commandResult),
	}
}

func (c *fakeSSHConnection) RunCommand(cmd string) (stdout, stderr string, err error) {
	c.commands = append(c.commands, cmd)
	if result, ok := c.results[cmd]; ok {
		return result.stdout, result.stderr, result.err
	}
	return "", "", nil
}

func (c *fakeSSHConnection) RunCommandStream(cmd string, stdout, stderr io.Writer) error {
	c.commands = append(c.commands, cmd)
	if result, ok := c.results[cmd]; ok {
		if result.stdout != "" && stdout != nil {
			_, _ = io.WriteString(stdout, result.stdout)
		}
		if result.stderr != "" && stderr != nil {
			_, _ = io.WriteString(stderr, result.stderr)
		}
		return result.err
	}
	return nil
}

func (c *fakeSSHConnection) RunScript(script string) (stdout, stderr string, err error) {
	c.commands = append(c.commands, script)
	return "", "", nil
}

func (c *fakeSSHConnection) Upload(localPath, remotePath string) error {
	c.uploads = append(c.uploads, [2]string{localPath, remotePath})
	return nil
}

func (c *fakeSSHConnection) Download(remotePath, localPath string) error {
	return nil
}

func (c *fakeSSHConnection) Close() error {
	return nil
}

func (c *fakeSSHConnection) IsAlive() bool {
	return true
}
