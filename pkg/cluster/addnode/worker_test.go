package addnode

import (
	"strings"
	"testing"
	"time"

	"github.com/rainbond/rainbond-offline-installer/internal/rke2"
	clusterstatus "github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

type scriptedClusterConnection struct {
	host      string
	responses map[string][]scriptedClusterResponse
	commands  []string
}

type scriptedClusterResponse struct {
	stdout string
	stderr string
	err    error
}

func (s *scriptedClusterConnection) RunCommand(cmd string) (string, string, error) {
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

func (s *scriptedClusterConnection) GetHost() string {
	return s.host
}

func (s *scriptedClusterConnection) Upload(localPath, remotePath string) error {
	return nil
}

func (s *scriptedClusterConnection) WriteFile(path, content string, mode int) error {
	return nil
}

func (s *scriptedClusterConnection) ReadFile(path string) (string, error) {
	return "", nil
}

func (s *scriptedClusterConnection) IsLocal() bool {
	return false
}

func TestWaitForNodesReadyUsesLegacyPathForMixedServerAndWorkerAdds(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "master1", Address: "10.0.0.10", InternalAddress: "10.0.0.10", User: "root", Password: "secret"},
			{Name: "master2", Address: "10.0.0.12", InternalAddress: "10.0.0.12", User: "root", Password: "secret"},
			{Name: "worker1", Address: "10.0.0.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:   []string{"master1", "master2"},
			Master: []string{"master1", "master2"},
			Worker: []string{"worker1"},
		},
	}
	clusterScope := &scope.ClusterScope{Cluster: cluster}
	nodes := []*v1alpha1.HostConfig{&cluster.Hosts[1], &cluster.Hosts[2]}

	originalWorkerPath := waitForWorkerNodesReadyStep
	originalLegacyPath := waitForNodesReadyLegacyStep
	defer func() {
		waitForWorkerNodesReadyStep = originalWorkerPath
		waitForNodesReadyLegacyStep = originalLegacyPath
	}()

	workerPathCalled := false
	legacyPathCalled := false
	waitForWorkerNodesReadyStep = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
		workerPathCalled = true
		return nil
	}
	waitForNodesReadyLegacyStep = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *clusterstatus.ClusterStatus) error {
		legacyPathCalled = true
		if len(nodes) != 2 || nodes[0].Name != "master2" || nodes[1].Name != "worker1" {
			t.Fatalf("legacy wait nodes = %#v, want master2 then worker1", nodes)
		}
		return nil
	}

	if err := waitForNodesReady(clusterScope, nodes, &clusterstatus.ClusterStatus{}); err != nil {
		t.Fatalf("waitForNodesReady() error = %v", err)
	}
	if workerPathCalled {
		t.Fatal("worker-only readiness path should not be used for mixed server/worker additions")
	}
	if !legacyPathCalled {
		t.Fatal("legacy readiness path was not used for mixed server/worker additions")
	}
}

func TestWaitForNodesReadyUsesWorkerOnlyPathWhenAllTargetsArePureWorkers(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "master1", Address: "10.0.0.10", InternalAddress: "10.0.0.10", User: "root", Password: "secret"},
			{Name: "worker1", Address: "10.0.0.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
			{Name: "worker2", Address: "10.0.0.12", InternalAddress: "10.0.0.12", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:   []string{"master1"},
			Master: []string{"master1"},
			Worker: []string{"worker1", "worker2"},
		},
	}
	clusterScope := &scope.ClusterScope{Cluster: cluster}
	nodes := []*v1alpha1.HostConfig{&cluster.Hosts[1], &cluster.Hosts[2]}

	originalWorkerPath := waitForWorkerNodesReadyStep
	originalLegacyPath := waitForNodesReadyLegacyStep
	defer func() {
		waitForWorkerNodesReadyStep = originalWorkerPath
		waitForNodesReadyLegacyStep = originalLegacyPath
	}()

	workerPathCalled := false
	legacyPathCalled := false
	waitForWorkerNodesReadyStep = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
		workerPathCalled = true
		if len(nodes) != 2 || nodes[0].Name != "worker1" || nodes[1].Name != "worker2" {
			t.Fatalf("worker wait nodes = %#v, want worker1 then worker2", nodes)
		}
		return nil
	}
	waitForNodesReadyLegacyStep = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *clusterstatus.ClusterStatus) error {
		legacyPathCalled = true
		return nil
	}

	if err := waitForNodesReady(clusterScope, nodes, &clusterstatus.ClusterStatus{}); err != nil {
		t.Fatalf("waitForNodesReady() error = %v", err)
	}
	if !workerPathCalled {
		t.Fatal("worker-only readiness path was not used for pure worker additions")
	}
	if legacyPathCalled {
		t.Fatal("legacy readiness path should not be used for pure worker additions")
	}
}

func TestWaitForWorkerNodesReadyClusterFirstWithReporterShowsClusterProgress(t *testing.T) {
	// InitForTest replaces the package-global logger; do not run concurrently.
	logger.InitForTest()

	clusterConn := &scriptedClusterConnection{
		host: "master1",
		responses: map[string][]scriptedClusterResponse{
			"/var/lib/rancher/rke2/bin/kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get nodes --no-headers": {
				{stdout: "master1 Ready control-plane 1m v1.30.0\nworker1 NotReady <none> 5s v1.30.0\n"},
				{stdout: "master1 Ready control-plane 1m v1.30.0\nworker1 Ready <none> 15s v1.30.0\n"},
			},
			"/var/lib/rancher/rke2/bin/kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get pods -n kube-system -o wide --no-headers": {
				{stdout: "kube-proxy-worker1 0/1 ContainerCreating 0 5s <none> worker1 <none> <none>\n"},
				{stdout: "kube-proxy-worker1 1/1 Running 0 15s 10.42.0.10 worker1 <none> <none>\n"},
			},
		},
	}

	connectCalls := 0
	var outputs []string
	err := waitForWorkerNodesReadyClusterFirstWithReporter(
		clusterConn,
		[]*v1alpha1.HostConfig{{Name: "worker1", Address: "10.0.0.11", User: "root"}},
		5*time.Second,
		time.Millisecond,
		func(host *v1alpha1.HostConfig) (rke2.Connection, error) {
			connectCalls++
			return nil, nil
		},
		func(msg string) {
			outputs = append(outputs, msg)
		},
	)
	if err != nil {
		t.Fatalf("waitForWorkerNodesReadyClusterFirstWithReporter() error = %v", err)
	}
	if connectCalls != 0 {
		t.Fatalf("connectCalls=%d, want no node diagnostics on success", connectCalls)
	}

	joined := strings.Join(outputs, "\n")
	for _, want := range []string{
		"[WaitAddedWorkersReady] Wait added workers ready",
		"message: [master1] waiting for cluster readiness: registered 1/1, ready 0/1, waiting nodes worker1",
		"message: [master1] kube-system pods 0/1 ready: kube-proxy-worker1(ContainerCreating)",
		"success: [master1] All 1 worker nodes are ready",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got output=%q, want substring %q", joined, want)
		}
	}
}

func TestWaitForWorkerNodesReadyClusterFirstWithReporterDefersDiagnosticsUntilTimeout(t *testing.T) {
	// InitForTest replaces the package-global logger; do not run concurrently.
	logger.InitForTest()

	clusterConn := &scriptedClusterConnection{
		host: "master1",
		responses: map[string][]scriptedClusterResponse{
			"/var/lib/rancher/rke2/bin/kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get nodes --no-headers": {
				{stdout: "master1 Ready control-plane 1m v1.30.0\n"},
				{stdout: "master1 Ready control-plane 1m v1.30.0\n"},
			},
			"/var/lib/rancher/rke2/bin/kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml get pods -n kube-system -o wide --no-headers": {
				{stdout: ""},
				{stdout: ""},
			},
		},
	}

	workerConn := &scriptedClusterConnection{
		host: "worker1",
		responses: map[string][]scriptedClusterResponse{
			"systemctl is-active rke2-agent": {
				{stdout: "inactive\n"},
			},
			"systemctl status rke2-agent --no-pager -l": {
				{stdout: "Active: activating (auto-restart)\n"},
			},
			"ss -lnt": {
				{stdout: ""},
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
				{stdout: "certificate signed by unknown authority\n"},
			},
		},
	}

	connectCalls := 0
	var outputs []string
	err := waitForWorkerNodesReadyClusterFirstWithReporter(
		clusterConn,
		[]*v1alpha1.HostConfig{{Name: "worker1", Address: "10.0.0.11", User: "root"}},
		3*time.Millisecond,
		time.Millisecond,
		func(host *v1alpha1.HostConfig) (rke2.Connection, error) {
			connectCalls++
			return workerConn, nil
		},
		func(msg string) {
			outputs = append(outputs, msg)
		},
	)
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if connectCalls != 1 {
		t.Fatalf("connectCalls=%d, want 1 deferred diagnostic connection", connectCalls)
	}

	joined := strings.Join(outputs, "\n")
	for _, want := range []string{
		"message: [master1] waiting for cluster readiness: registered 0/1, ready 0/1, waiting nodes worker1",
		"failed: [worker1] Wait added workers ready timed out",
		"message: [worker1] evidence: certificate signed by unknown authority",
		`command: [worker1] ssh root@10.0.0.11 "journalctl -u rke2-agent -n 200 --no-pager"`,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got output=%q, want substring %q", joined, want)
		}
	}
}
