package status

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

func TestDetectClusterStatusIncludesLiveRKE2Role(t *testing.T) {
	logger.InitForTest()

	cluster := testStatusCluster()

	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"master-1": newFakeStatusConnection(map[string]fakeCommandResult{
				clusterExistsCommand():     {stdout: "exists\n"},
				kubernetesVersionCommand(): {stdout: "v1.31.6+rke2r1\n"},
				nodeListCommand(): {
					stdout: "master-1 v1.31.6+rke2r1 10.0.0.10 true True\nworker-1 v1.31.6+rke2r1 10.0.0.11 <none> True\nworker-2 v1.31.6+rke2r1 10.0.0.12 <none> True\n",
				},
				serverTokenCommand():      {stdout: "token\n"},
				rke2ServerActiveCommand(): {stdout: "active\n"},
				rke2AgentActiveCommand():  {stdout: "inactive\n"},
			}),
			"worker-1": newFakeStatusConnection(map[string]fakeCommandResult{
				rke2ServerActiveCommand(): {stdout: "inactive\n"},
				rke2AgentActiveCommand():  {stdout: "active\n"},
			}),
			"worker-2": newFakeStatusConnection(map[string]fakeCommandResult{
				rke2ServerActiveCommand(): {stdout: "inactive\n"},
				rke2AgentActiveCommand():  {stdout: "inactive\n"},
			}),
		},
	}

	detector := NewDetector(cluster, manager)
	clusterStatus, err := detector.DetectClusterStatus()
	if err != nil {
		t.Fatalf("DetectClusterStatus() error = %v, want nil", err)
	}

	snapshot := clusterStatus.Snapshot()

	if got := snapshot.Nodes["master-1"].RKE2Role; got != "server" {
		t.Fatalf("master-1 RKE2Role = %q, want %q", got, "server")
	}
	if got := snapshot.Nodes["worker-1"].RKE2Role; got != "agent" {
		t.Fatalf("worker-1 RKE2Role = %q, want %q", got, "agent")
	}
	if got := snapshot.Nodes["worker-2"].RKE2Role; got != "unknown" {
		t.Fatalf("worker-2 RKE2Role = %q, want %q", got, "unknown")
	}
}

func TestGetNodeListIncludesNormalizedArchitectureAndServerRole(t *testing.T) {
	logger.InitForTest()

	conn := newFakeStatusConnection(map[string]fakeCommandResult{
		nodeListCommand(): {stdout: `{
  "items": [
    {
      "metadata": {"name": "master-1", "labels": {"node-role.kubernetes.io/control-plane": ""}},
      "status": {
        "addresses": [{"type": "InternalIP", "address": "10.0.0.10"}],
        "nodeInfo": {"architecture": "amd64", "kubeletVersion": "v1.31.6+rke2r1"},
        "conditions": [{"type": "Ready", "status": "True"}]
      }
    },
    {
      "metadata": {"name": "worker-arm", "labels": {}},
      "status": {
        "addresses": [{"type": "InternalIP", "address": "10.0.0.11"}],
        "nodeInfo": {"architecture": "arm64", "kubeletVersion": "v1.31.6+rke2r1"},
        "conditions": [{"type": "Ready", "status": "True"}]
      }
    }
  ]
}`},
	})

	nodes, err := NewDetector(testStatusCluster(), nil).getNodeList(conn)
	if err != nil {
		t.Fatalf("getNodeList() error = %v", err)
	}

	master := nodes["master-1"]
	if master.Architecture != "amd64" || !master.Server || !master.ServerRoleKnown {
		t.Fatalf("master facts = %#v, want amd64 authoritative server", master)
	}
	worker := nodes["worker-arm"]
	if worker.Architecture != "arm64" || worker.Server || !worker.ServerRoleKnown {
		t.Fatalf("worker facts = %#v, want arm64 authoritative worker", worker)
	}

	snapshot := (&ClusterStatus{Exists: true, Nodes: nodes}).Snapshot()
	if got := snapshot.Nodes["worker-arm"].Architecture; got != "arm64" {
		t.Fatalf("snapshot architecture = %q, want arm64", got)
	}
}

func TestDetectClusterStatusUsesInternalAddressForJoinEndpoint(t *testing.T) {
	logger.InitForTest()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "master-1", Address: "203.0.113.10", InternalAddress: "10.0.0.10", User: "root", Password: "secret"},
			{Name: "worker-1", Address: "203.0.113.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Master: []string{"master-1"},
			Etcd:   []string{"master-1"},
			Worker: []string{"worker-1"},
		},
	}

	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"master-1": newFakeStatusConnection(map[string]fakeCommandResult{
				clusterExistsCommand():     {stdout: "exists\n"},
				kubernetesVersionCommand(): {stdout: "v1.31.6+rke2r1\n"},
				nodeListCommand(): {
					stdout: "master-1 v1.31.6+rke2r1 10.0.0.10 true True\n",
				},
				serverTokenCommand():      {stdout: "token\n"},
				rke2ServerActiveCommand(): {stdout: "active\n"},
				rke2AgentActiveCommand():  {stdout: "inactive\n"},
			}),
		},
	}

	detector := NewDetector(cluster, manager)
	clusterStatus, err := detector.DetectClusterStatus()
	if err != nil {
		t.Fatalf("DetectClusterStatus() error = %v, want nil", err)
	}

	if got, want := clusterStatus.APIServerEndpoint, "https://10.0.0.10:9345"; got != want {
		t.Fatalf("APIServerEndpoint = %q, want %q", got, want)
	}
	if strings.Contains(clusterStatus.APIServerEndpoint, "203.0.113.10") {
		t.Fatalf("APIServerEndpoint = %q, must not use public SSH address for RKE2 join", clusterStatus.APIServerEndpoint)
	}
	if got, want := clusterStatus.FirstMasterIP, "10.0.0.10"; got != want {
		t.Fatalf("FirstMasterIP = %q, want %q", got, want)
	}
}

func TestDetectClusterStatusUsesConfiguredRegistrationAddressForJoinEndpoint(t *testing.T) {
	logger.InitForTest()

	cluster := testStatusCluster()
	cluster.Kubernetes.RegistrationAddress = "rke2.internal.example"

	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"master-1": newFakeStatusConnection(map[string]fakeCommandResult{
				clusterExistsCommand():     {stdout: "exists\n"},
				kubernetesVersionCommand(): {stdout: "v1.31.6+rke2r1\n"},
				nodeListCommand(): {
					stdout: "master-1 v1.31.6+rke2r1 10.0.0.10 true True\n",
				},
				serverTokenCommand():      {},
				rke2ServerActiveCommand(): {stdout: "active\n"},
				rke2AgentActiveCommand():  {stdout: "inactive\n"},
			}),
		},
	}

	detector := NewDetector(cluster, manager)
	clusterStatus, err := detector.DetectClusterStatus()
	if err != nil {
		t.Fatalf("DetectClusterStatus() error = %v, want nil", err)
	}

	if got, want := clusterStatus.APIServerEndpoint, "https://rke2.internal.example:9345"; got != want {
		t.Fatalf("APIServerEndpoint = %q, want %q", got, want)
	}
	if got, want := clusterStatus.FirstMasterIP, "10.0.0.10"; got != want {
		t.Fatalf("FirstMasterIP = %q, want %q", got, want)
	}
}

func TestDetectClusterStatusIncludesReadyState(t *testing.T) {
	logger.InitForTest()

	cluster := testStatusCluster()

	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"master-1": newFakeStatusConnection(map[string]fakeCommandResult{
				clusterExistsCommand():     {stdout: "exists\n"},
				kubernetesVersionCommand(): {stdout: "v1.31.6+rke2r1\n"},
				nodeListCommand(): {
					stdout: "master-1 v1.31.6+rke2r1 10.0.0.10 true True\nworker-1 v1.31.6+rke2r1 10.0.0.11 <none> False\nworker-2 v1.31.6+rke2r1 10.0.0.12 <none> True\n",
				},
				serverTokenCommand():      {stdout: "token\n"},
				rke2ServerActiveCommand(): {stdout: "active\n"},
				rke2AgentActiveCommand():  {stdout: "inactive\n"},
			}),
			"worker-1": newFakeStatusConnection(map[string]fakeCommandResult{
				rke2ServerActiveCommand(): {stdout: "inactive\n"},
				rke2AgentActiveCommand():  {stdout: "active\n"},
			}),
			"worker-2": newFakeStatusConnection(map[string]fakeCommandResult{
				rke2ServerActiveCommand(): {stdout: "inactive\n"},
				rke2AgentActiveCommand():  {stdout: "inactive\n"},
			}),
		},
	}

	detector := NewDetector(cluster, manager)
	clusterStatus, err := detector.DetectClusterStatus()
	if err != nil {
		t.Fatalf("DetectClusterStatus() error = %v, want nil", err)
	}

	snapshot := clusterStatus.Snapshot()

	if !snapshot.Exists {
		t.Fatal("snapshot.Exists = false, want true")
	}
	if !snapshot.Nodes["master-1"].Registered {
		t.Fatal("master-1 Registered = false, want true")
	}
	if !snapshot.Nodes["master-1"].Ready {
		t.Fatal("master-1 Ready = false, want true")
	}
	if !snapshot.Nodes["worker-1"].Registered {
		t.Fatal("worker-1 Registered = false, want true")
	}
	if snapshot.Nodes["worker-1"].Ready {
		t.Fatal("worker-1 Ready = true, want false")
	}
}

func TestDetectClusterStatusLogsUniqueNodeCount(t *testing.T) {
	logger.InitForTest()

	cluster := testStatusCluster()

	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"master-1": newFakeStatusConnection(map[string]fakeCommandResult{
				clusterExistsCommand():     {stdout: "exists\n"},
				kubernetesVersionCommand(): {stdout: "v1.31.6+rke2r1\n"},
				nodeListCommand(): {
					stdout: "master-1 v1.31.6+rke2r1 10.0.0.10 true True\nworker-1 v1.31.6+rke2r1 10.0.0.11 <none> True\nworker-2 v1.31.6+rke2r1 10.0.0.12 <none> True\n",
				},
				serverTokenCommand():      {stdout: "token\n"},
				rke2ServerActiveCommand(): {stdout: "active\n"},
				rke2AgentActiveCommand():  {stdout: "inactive\n"},
			}),
			"worker-1": newFakeStatusConnection(map[string]fakeCommandResult{
				rke2ServerActiveCommand(): {stdout: "inactive\n"},
				rke2AgentActiveCommand():  {stdout: "active\n"},
			}),
			"worker-2": newFakeStatusConnection(map[string]fakeCommandResult{
				rke2ServerActiveCommand(): {stdout: "inactive\n"},
				rke2AgentActiveCommand():  {stdout: "inactive\n"},
			}),
		},
	}

	var buf bytes.Buffer
	oldOutput := logger.Log.Out
	logger.Log.SetOutput(&buf)
	defer logger.Log.SetOutput(oldOutput)

	detector := NewDetector(cluster, manager)
	if _, err := detector.DetectClusterStatus(); err != nil {
		t.Fatalf("DetectClusterStatus() error = %v, want nil", err)
	}

	output := buf.String()
	if !strings.Contains(output, "✓ Found 3 nodes in cluster") {
		t.Fatalf("DetectClusterStatus() log output = %q, want unique node count", output)
	}
}

type fakeSSHManager struct {
	connections map[string]*fakeSSHConnection
}

func (m *fakeSSHManager) Connect(host *v1alpha1.HostConfig) (scope.SSHConnection, error) {
	conn, ok := m.connections[host.Name]
	if !ok {
		return nil, fmt.Errorf("no connection for host %s", host.Name)
	}
	return conn, nil
}

func (m *fakeSSHManager) Close() error { return nil }

type fakeCommandResult struct {
	stdout string
	stderr string
	err    error
}

type fakeSSHConnection struct {
	results map[string]fakeCommandResult
}

func newFakeStatusConnection(results map[string]fakeCommandResult) *fakeSSHConnection {
	return &fakeSSHConnection{results: results}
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
	return "", "", fmt.Errorf("unexpected script: %s", script)
}

func (c *fakeSSHConnection) Upload(localPath, remotePath string) error {
	return fmt.Errorf("unexpected upload")
}

func (c *fakeSSHConnection) Download(remotePath, localPath string) error {
	return fmt.Errorf("unexpected download")
}

func (c *fakeSSHConnection) Close() error { return nil }

func (c *fakeSSHConnection) IsAlive() bool { return true }

func testStatusCluster() *v1alpha1.Cluster {
	return &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "master-1", Address: "10.0.0.10", InternalAddress: "10.0.0.10", User: "root", Password: "secret"},
			{Name: "worker-1", Address: "10.0.0.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
			{Name: "worker-2", Address: "10.0.0.12", InternalAddress: "10.0.0.12", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Master: []string{"master-1"},
			Worker: []string{"worker-1", "worker-2"},
			Etcd:   []string{"master-1"},
		},
	}
}

func clusterExistsCommand() string {
	return fmt.Sprintf("test -f %s && echo 'exists' || echo 'not_exists'", KubeconfigPath)
}

func kubernetesVersionCommand() string {
	return fmt.Sprintf("KUBECONFIG=%s /var/lib/rancher/rke2/bin/kubectl version --short 2>/dev/null | grep 'Server Version' | awk '{print $3}'", KubeconfigPath)
}

func nodeListCommand() string {
	return fmt.Sprintf("KUBECONFIG=%s /var/lib/rancher/rke2/bin/kubectl get nodes -o json", KubeconfigPath)
}

func serverTokenCommand() string {
	return fmt.Sprintf("cat %s", ServerTokenFile)
}

func rke2ServerActiveCommand() string {
	return "systemctl is-active rke2-server 2>/dev/null"
}

func rke2AgentActiveCommand() string {
	return "systemctl is-active rke2-agent 2>/dev/null"
}
