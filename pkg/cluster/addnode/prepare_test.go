package addnode

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/internal/optimize"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

type prepareFakeSSHManager struct {
	conn *prepareFakeSSHConn
	err  error
}

func (m *prepareFakeSSHManager) Connect(*v1alpha1.HostConfig) (scope.SSHConnection, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.conn, nil
}
func (m *prepareFakeSSHManager) Close() error { return nil }

type prepareFakeSSHConn struct {
	inspectOutputs []string
	inspectCalls   int
	applyErr       error
	applyStderr    string
	applyCalls     int
	cleanupCalls   int
}

func (c *prepareFakeSSHConn) RunCommand(cmd string) (string, string, error) {
	if cmd == optimize.InspectAppArmorCommand {
		idx := c.inspectCalls
		if idx >= len(c.inspectOutputs) {
			idx = len(c.inspectOutputs) - 1
		}
		c.inspectCalls++
		return c.inspectOutputs[idx], "", nil
	}
	if cmd == optimize.CleanupAppArmorCommand {
		c.cleanupCalls++
		return "STATUS=removed\n", "", nil
	}
	return "", "", nil
}

func (c *prepareFakeSSHConn) RunCommandStream(string, io.Writer, io.Writer) error { return nil }
func (c *prepareFakeSSHConn) RunScript(script string) (string, string, error) {
	if strings.Contains(script, optimize.AppArmorSysctlFilePath) {
		c.applyCalls++
		return "", c.applyStderr, c.applyErr
	}
	return "", "", nil
}
func (c *prepareFakeSSHConn) Upload(string, string) error   { return nil }
func (c *prepareFakeSSHConn) Download(string, string) error { return nil }
func (c *prepareFakeSSHConn) Close() error                  { return nil }
func (c *prepareFakeSSHConn) IsAlive() bool                 { return true }

func newAddNodeScope(host *v1alpha1.HostConfig, conn *prepareFakeSSHConn) *scope.ClusterScope {
	return &scope.ClusterScope{
		Cluster: &v1alpha1.Cluster{
			Hosts:      []v1alpha1.HostConfig{*host},
			RoleGroups: v1alpha1.RoleGroups{Worker: []string{host.Name}},
			Kubernetes: v1alpha1.KubernetesConfig{Version: "v1.30.4+rke2r1"},
		},
		SSHManager: &prepareFakeSSHManager{conn: conn},
	}
}

func TestPrepareNodeSystemAppliesAndVerifiesAppArmorWorkaround(t *testing.T) {
	logger.InitForTest()
	host := &v1alpha1.HostConfig{Name: "worker2", Address: "10.0.0.2"}
	conn := &prepareFakeSSHConn{
		inspectOutputs: []string{
			"knob=1\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=none\nboot_source=\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
			"knob=0\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=present_managed\nboot_persisted=0\nboot_source=/etc/sysctl.d/99-rainbond-apparmor.conf\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
		},
	}

	if err := PrepareNodeSystem(newAddNodeScope(host, conn), host); err != nil {
		t.Fatalf("PrepareNodeSystem() error = %v, want nil", err)
	}
	if conn.applyCalls != 1 || conn.inspectCalls != 2 {
		t.Fatalf("applyCalls=%d inspectCalls=%d, want 1 and 2", conn.applyCalls, conn.inspectCalls)
	}
}

func TestPrepareNodeSystemBlocksOnEmptyIncompleteOrMissingManagedPostVerify(t *testing.T) {
	logger.InitForTest()
	cases := []struct {
		name           string
		inspectOutputs []string
		wantCleanup    int
	}{
		{
			name:           "empty initial inspect output",
			inspectOutputs: []string{""},
			wantCleanup:    0,
		},
		{
			name: "empty post-apply inspect output",
			inspectOutputs: []string{
				"knob=1\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=none\nboot_source=\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
				"",
			},
			wantCleanup: 1,
		},
		{
			name: "post-apply returns knob=absent",
			inspectOutputs: []string{
				"knob=1\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=none\nboot_source=\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
				"knob=absent\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=none\nboot_source=\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
			},
			wantCleanup: 1,
		},
		{
			name: "post-apply missing managed file despite another file setting 0",
			inspectOutputs: []string{
				"knob=1\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=none\nboot_source=\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
				"knob=0\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=0\nboot_source=/etc/sysctl.d/90-other.conf\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
			},
			wantCleanup: 1,
		},
		{
			name: "post-apply truncated 5-field output missing conflict keys",
			inspectOutputs: []string{
				"knob=1\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=none\nboot_source=\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
				"knob=0\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=present_managed\nboot_persisted=0\n",
			},
			wantCleanup: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := &v1alpha1.HostConfig{Name: "worker2", Address: "10.0.0.2"}
			conn := &prepareFakeSSHConn{inspectOutputs: tc.inspectOutputs}
			if err := PrepareNodeSystem(newAddNodeScope(host, conn), host); err == nil {
				t.Fatalf("PrepareNodeSystem() error = nil, want blocking error for %s", tc.name)
			}
			if conn.cleanupCalls != tc.wantCleanup {
				t.Fatalf("cleanupCalls = %d, want %d", conn.cleanupCalls, tc.wantCleanup)
			}
		})
	}
}

func TestPrepareNodeSystemHandlesContainerdBranchesAccurately(t *testing.T) {
	logger.InitForTest()

	// 2.4.2 is unpatched -> MUST apply workaround.
	host := &v1alpha1.HostConfig{Name: "worker2", Address: "10.0.0.2"}
	conn242 := &prepareFakeSSHConn{
		inspectOutputs: []string{
			"knob=1\napparmor_enabled=Y\ncontainerd_version=containerd containerd.io v2.4.2 abc\nmanaged_file=absent\nboot_persisted=none\nboot_source=\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
			"knob=0\napparmor_enabled=Y\ncontainerd_version=containerd containerd.io v2.4.2 abc\nmanaged_file=present_managed\nboot_persisted=0\nboot_source=/etc/sysctl.d/99-rainbond-apparmor.conf\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
		},
	}
	if err := PrepareNodeSystem(newAddNodeScope(host, conn242), host); err != nil {
		t.Fatalf("PrepareNodeSystem(2.4.2) error = %v", err)
	}
	if conn242.applyCalls != 1 {
		t.Fatalf("2.4.2 applyCalls = %d, want 1 (2.4.2 is unpatched)", conn242.applyCalls)
	}

	// 2.0.15 is patched -> MUST skip workaround.
	conn2015 := &prepareFakeSSHConn{
		inspectOutputs: []string{
			"knob=1\napparmor_enabled=Y\ncontainerd_version=containerd containerd.io v2.0.15 abc\nmanaged_file=absent\nboot_persisted=none\nboot_source=\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
		},
	}
	if err := PrepareNodeSystem(newAddNodeScope(host, conn2015), host); err != nil {
		t.Fatalf("PrepareNodeSystem(2.0.15) error = %v", err)
	}
	if conn2015.applyCalls != 0 {
		t.Fatalf("2.0.15 applyCalls = %d, want 0 (2.0.15 is patched)", conn2015.applyCalls)
	}
}

func TestPrepareNodeSystemBlocksWhenAppArmorApplyFails(t *testing.T) {
	logger.InitForTest()
	host := &v1alpha1.HostConfig{Name: "worker2", Address: "10.0.0.2"}
	conn := &prepareFakeSSHConn{
		inspectOutputs: []string{
			"knob=1\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=none\nboot_source=\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
		},
		applyErr:    fmt.Errorf("exit status 1"),
		applyStderr: "failed to apply runtime sysctl",
	}

	err := PrepareNodeSystem(newAddNodeScope(host, conn), host)
	if err == nil {
		t.Fatal("PrepareNodeSystem() error = nil, want blocking error")
	}
	if !strings.Contains(err.Error(), "worker2") || !strings.Contains(err.Error(), "failed to apply runtime sysctl") {
		t.Fatalf("PrepareNodeSystem() error = %v, want host name and stderr details", err)
	}
}

func TestInspectAddNodeAppArmorFindsAffectedNodesBeforeConfirm(t *testing.T) {
	host := &v1alpha1.HostConfig{Name: "worker2", Address: "10.0.0.2"}
	conn := &prepareFakeSSHConn{
		inspectOutputs: []string{
			"knob=1\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=none\nboot_source=\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
		},
	}
	affected, err := inspectAddNodeAppArmor(newAddNodeScope(host, conn), []*v1alpha1.HostConfig{host})
	if err != nil {
		t.Fatalf("inspectAddNodeAppArmor() error = %v", err)
	}
	if len(affected) != 1 || affected[0] != "worker2" {
		t.Fatalf("affected = %v, want [worker2]", affected)
	}
}

func TestPrepareNodeSystemSkipsPatchedTargetRKE2Version(t *testing.T) {
	logger.InitForTest()
	host := &v1alpha1.HostConfig{Name: "worker2", Address: "10.0.0.2"}
	conn := &prepareFakeSSHConn{
		inspectOutputs: []string{
			"knob=1\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=none\nboot_source=\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
		},
	}
	cs := newAddNodeScope(host, conn)
	cs.Cluster.Kubernetes.Version = "v1.37.4+rke2r1"

	if err := PrepareNodeSystem(cs, host); err != nil {
		t.Fatalf("PrepareNodeSystem(v1.37.4+rke2r1) error = %v, want nil", err)
	}
	if conn.applyCalls != 0 {
		t.Fatalf("applyCalls = %d, want 0 for known patched target RKE2 version v1.37.4+rke2r1", conn.applyCalls)
	}
}
