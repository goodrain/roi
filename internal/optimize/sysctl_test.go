package optimize

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

type fakeSSHManager struct {
	conn *fakeSSHConnection
}

func (m *fakeSSHManager) Connect(host *v1alpha1.HostConfig) (scope.SSHConnection, error) {
	return m.conn, nil
}

func (m *fakeSSHManager) Close() error { return nil }

type fakeCommandResult struct {
	stdout string
	stderr string
	err    error
}

type fakeSSHConnection struct {
	results map[string]fakeCommandResult
	scripts []string
}

func (c *fakeSSHConnection) RunCommand(cmd string) (stdout, stderr string, err error) {
	result, ok := c.results[cmd]
	if !ok {
		return "", "", fmt.Errorf("unexpected command: %s", cmd)
	}
	return result.stdout, result.stderr, result.err
}

func (c *fakeSSHConnection) RunCommandStream(cmd string, stdout, stderr io.Writer) error {
	return fmt.Errorf("unexpected stream command: %s", cmd)
}

func (c *fakeSSHConnection) RunScript(script string) (stdout, stderr string, err error) {
	c.scripts = append(c.scripts, script)
	return "", "", nil
}

func (c *fakeSSHConnection) Upload(localPath, remotePath string) error {
	return fmt.Errorf("unexpected upload")
}

func (c *fakeSSHConnection) Download(remotePath, localPath string) error {
	return fmt.Errorf("unexpected download")
}

func (c *fakeSSHConnection) Close() error { return nil }

func (c *fakeSSHConnection) IsAlive() bool { return true }

func TestSysctlOptimizerSkipsWhenRainbondOptimizationMarkerExists(t *testing.T) {
	logger.InitForTest()

	conn := &fakeSSHConnection{
		results: map[string]fakeCommandResult{
			"grep -q 'Rainbond System Optimization' /etc/sysctl.conf": {},
			"lsmod | grep -q br_netfilter":                            {},
			"lsmod | grep -q ip_vs":                                   {},
			"lsmod | grep -q ip_vs_rr":                                {},
			"lsmod | grep -q ip_vs_wrr":                               {},
			"lsmod | grep -q ip_vs_sh":                                {},
			"lsmod | grep -q nf_conntrack":                            {},
		},
	}
	optimizer := NewSysctlOptimizer(&fakeSSHManager{conn: conn})

	result, err := optimizer.Optimize(&HostOptimizeConfig{
		Host: &v1alpha1.HostConfig{Name: "node1"},
		Config: &OptimizeConfig{
			Sysctl: SysctlConfig{Parameters: DefaultSysctlParams},
		},
	})
	if err != nil {
		t.Fatalf("Optimize() error = %v", err)
	}
	if result == nil || !result.Skipped {
		t.Fatalf("Optimize() result = %#v, want skipped result", result)
	}
	for _, script := range conn.scripts {
		if strings.Contains(script, "/etc/sysctl.conf") {
			t.Fatalf("Optimize() should not write sysctl config when marker exists, scripts = %#v", conn.scripts)
		}
	}
}
