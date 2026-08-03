package addnode

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"

	clusterstatus "github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/options"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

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

type fakeSSHConnection struct {
	results map[string]commandResult
}

type commandResult struct {
	stdout string
	stderr string
	err    error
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

func TestSelectTargetNodesReturnsExplicitTargetsInOrder(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "worker1", Address: "10.0.0.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
			{Name: "worker2", Address: "10.0.0.12", InternalAddress: "10.0.0.12", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Worker: []string{"worker1", "worker2"},
		},
	}

	diff := &NodeDiff{
		NewNodes: []*v1alpha1.HostConfig{
			&cluster.Hosts[0],
			&cluster.Hosts[1],
		},
	}

	targets, err := selectTargetNodes(cluster, diff, []string{"worker2", "worker1"})
	if err != nil {
		t.Fatalf("selectTargetNodes() error = %v", err)
	}
	if len(targets) != 2 || targets[0].Name != "worker2" || targets[1].Name != "worker1" {
		t.Fatalf("targets = %#v, want worker2 then worker1", targets)
	}
}

func TestSelectTargetNodesRejectsNodeOutsideDiff(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "worker1", Address: "10.0.0.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
			{Name: "worker2", Address: "10.0.0.12", InternalAddress: "10.0.0.12", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Worker: []string{"worker1", "worker2"},
		},
	}

	diff := &NodeDiff{
		NewNodes: []*v1alpha1.HostConfig{
			&cluster.Hosts[0],
		},
	}

	if _, err := selectTargetNodes(cluster, diff, []string{"worker2"}); err == nil {
		t.Fatal("selectTargetNodes() = nil, want error for target outside diff")
	}
}

func TestValidateAddNodeArchitectureAllowsMixedWorkersWithMultiArch(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "master-1", Address: "10.0.0.10", InternalAddress: "10.0.0.10"},
			{Name: "worker-arm", Address: "10.0.0.11", InternalAddress: "10.0.0.11"},
		},
		RoleGroups: v1alpha1.RoleGroups{Master: []string{"master-1"}, Etcd: []string{"master-1"}, Worker: []string{"worker-arm"}},
	}
	clusterScope := &scope.ClusterScope{
		Cluster: cluster,
		Options: &options.InstallOptions{MultiArch: true},
		SSHManager: &fakeSSHManager{connections: map[string]*fakeSSHConnection{
			"worker-arm": {results: map[string]commandResult{"uname -m": {stdout: "aarch64\n"}}},
		}},
	}
	clusterStatus := &clusterstatus.ClusterStatus{Nodes: map[string]*clusterstatus.NodeInfo{
		"master-1": {
			Name: "master-1", Architecture: "amd64", Server: true, ServerRoleKnown: true, Registered: true,
		},
	}}

	if err := validateAddNodeArchitecture(clusterScope, []*v1alpha1.HostConfig{&cluster.Hosts[1]}, clusterStatus); err != nil {
		t.Fatalf("validateAddNodeArchitecture() error = %v", err)
	}
}

func TestAddNodesArchitectureFailurePrecedesArtifactPreparation(t *testing.T) {
	logger.InitForTest()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "master-1", Address: "10.0.0.10", InternalAddress: "10.0.0.10"},
			{Name: "master-arm", Address: "10.0.0.11", InternalAddress: "10.0.0.11"},
		},
		RoleGroups: v1alpha1.RoleGroups{Master: []string{"master-1", "master-arm"}, Etcd: []string{"master-1", "master-arm"}},
	}
	clusterScope := &scope.ClusterScope{
		Cluster: cluster,
		Options: &options.InstallOptions{MultiArch: true},
		SSHManager: &fakeSSHManager{connections: map[string]*fakeSSHConnection{
			"master-arm": {results: map[string]commandResult{"uname -m": {stdout: "aarch64\n"}}},
		}},
	}
	clusterStatus := &clusterstatus.ClusterStatus{Nodes: map[string]*clusterstatus.NodeInfo{
		"master-1": {
			Name: "master-1", Architecture: "amd64", Server: true, ServerRoleKnown: true, Registered: true,
		},
	}}

	originalPrepare := prepareRKE2ArtifactsStep
	defer func() { prepareRKE2ArtifactsStep = originalPrepare }()
	prepared := false
	prepareRKE2ArtifactsStep = func(cluster *v1alpha1.Cluster, packageMode string, multiArch bool) error {
		prepared = true
		return nil
	}

	err := AddNodes(clusterScope, []*v1alpha1.HostConfig{&cluster.Hosts[1]}, clusterStatus, ExecutionOptions{SkipConfirm: true})
	if err == nil || !strings.Contains(err.Error(), "server") {
		t.Fatalf("AddNodes() error = %v, want server architecture mismatch", err)
	}
	if prepared {
		t.Fatal("RKE2 artifacts were prepared before architecture validation")
	}
}

func TestValidateOfflineExpandPrerequisitesRejectsMissingNFSClient(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "worker1", Address: "10.0.0.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Worker: []string{"worker1"},
		},
		Storage: v1alpha1.StorageConfig{
			NFS: v1alpha1.NFSConfig{
				Enabled:   true,
				SharePath: "/nfs-data/k8s",
			},
		},
	}

	clusterScope := &scope.ClusterScope{
		Cluster: cluster,
		Options: nil,
		SSHManager: &fakeSSHManager{
			connections: map[string]*fakeSSHConnection{
				"worker1": {
					results: map[string]commandResult{
						nfsClientCheckCommand: {err: fmt.Errorf("not found")},
					},
				},
			},
		},
	}

	err := validateOfflineExpandPrerequisites(clusterScope, []*v1alpha1.HostConfig{&cluster.Hosts[0]})
	if err == nil {
		t.Fatal("validateOfflineExpandPrerequisites() = nil, want error when nfs client is missing")
	}
	if !strings.Contains(err.Error(), "worker1") {
		t.Fatalf("validateOfflineExpandPrerequisites() error = %v, want node name", err)
	}
}

func TestValidateOfflineExpandPrerequisitesAcceptsNFSClient(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "worker1", Address: "10.0.0.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Worker: []string{"worker1"},
		},
		Storage: v1alpha1.StorageConfig{
			NFS: v1alpha1.NFSConfig{
				Enabled:   true,
				SharePath: "/nfs-data/k8s",
			},
		},
	}

	clusterScope := &scope.ClusterScope{
		Cluster: cluster,
		Options: nil,
		SSHManager: &fakeSSHManager{
			connections: map[string]*fakeSSHConnection{
				"worker1": {
					results: map[string]commandResult{
						nfsClientCheckCommand: {stdout: "/usr/sbin/mount.nfs\n"},
					},
				},
			},
		},
	}

	if err := validateOfflineExpandPrerequisites(clusterScope, []*v1alpha1.HostConfig{&cluster.Hosts[0]}); err != nil {
		t.Fatalf("validateOfflineExpandPrerequisites() error = %v", err)
	}
}

func TestSelectPruneNodeRequiresHostCredentialsInConfig(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "worker1", Address: "10.0.0.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
		},
	}

	snapshot := &clusterstatus.ClusterSnapshot{
		Exists: true,
		Nodes: map[string]clusterstatus.LiveNode{
			"worker2": {
				Name:       "worker2",
				InternalIP: "10.0.0.12",
				Registered: true,
				Ready:      true,
				RKE2Role:   "agent",
			},
		},
	}

	if _, err := selectPruneTargets(cluster, snapshot, []string{"worker2"}); err == nil {
		t.Fatal("selectPruneTargets() = nil, want error when host credentials are absent from config")
	}
}

func TestAddNodesLogsCompactSectionsAndNodeContext(t *testing.T) {
	logger.InitForTest()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "worker1", Address: "10.0.0.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
			{Name: "worker2", Address: "10.0.0.12", InternalAddress: "10.0.0.12", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Worker: []string{"worker1", "worker2"},
		},
	}

	clusterScope := &scope.ClusterScope{
		Cluster: cluster,
	}

	originalPrepareRKE2ArtifactsStep := prepareRKE2ArtifactsStep
	originalValidateAddNodeArchitectureStep := validateAddNodeArchitectureStep
	originalPrepareSystemDependenciesStep := prepareSystemDependenciesStep
	originalPrepareNodesConcurrentlyStep := prepareNodesConcurrentlyStep
	originalInstallNodeStep := installNodeStep
	originalWaitNodesReadyStep := waitNodesReadyStep
	originalConfigureNodesStep := configureNodesStep
	defer func() {
		prepareRKE2ArtifactsStep = originalPrepareRKE2ArtifactsStep
		validateAddNodeArchitectureStep = originalValidateAddNodeArchitectureStep
		prepareSystemDependenciesStep = originalPrepareSystemDependenciesStep
		prepareNodesConcurrentlyStep = originalPrepareNodesConcurrentlyStep
		installNodeStep = originalInstallNodeStep
		waitNodesReadyStep = originalWaitNodesReadyStep
		configureNodesStep = originalConfigureNodesStep
	}()

	validateAddNodeArchitectureStep = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *clusterstatus.ClusterStatus, multiArch ...bool) error {
		return nil
	}
	prepareRKE2ArtifactsStep = func(cluster *v1alpha1.Cluster, packageMode string, multiArch bool) error { return nil }
	prepareSystemDependenciesStep = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error { return nil }
	prepareNodesConcurrentlyStep = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error { return nil }
	installNodeStep = func(clusterScope *scope.ClusterScope, host *v1alpha1.HostConfig, clusterStatus *clusterstatus.ClusterStatus, packageMode string) error {
		return nil
	}
	waitNodesReadyStep = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *clusterstatus.ClusterStatus) error {
		return nil
	}
	configureNodesStep = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *clusterstatus.ClusterStatus) error {
		return nil
	}

	var buf bytes.Buffer
	oldOutput := logger.Log.Out
	logger.Log.SetOutput(&buf)
	defer logger.Log.SetOutput(oldOutput)

	err := AddNodes(clusterScope, []*v1alpha1.HostConfig{&cluster.Hosts[0], &cluster.Hosts[1]}, &clusterstatus.ClusterStatus{}, ExecutionOptions{
		SkipConfirm: true,
	})
	if err != nil {
		t.Fatalf("AddNodes() error = %v, want nil", err)
	}

	output := buf.String()
	for _, want := range []string{
		"[add-nodes] Preparing RKE2 Artifacts",
		"[add-nodes] Preparing New Nodes",
		"[worker1][1/2] Installing RKE2",
		"[worker2][2/2] Installing RKE2",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("AddNodes() log output = %q, want substring %q", output, want)
		}
	}
	if strings.Contains(output, "INFO: \n") {
		t.Fatalf("AddNodes() log output = %q, want no empty info log lines", output)
	}
	if strings.Contains(output, "Adding node 1/2: worker1") {
		t.Fatalf("AddNodes() log output = %q, want compact node phase header instead of legacy line", output)
	}
}

func TestAddSingleNodeLogsCompactSectionsAndNodeContext(t *testing.T) {
	logger.InitForTest()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "worker1", Address: "10.0.0.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Worker: []string{"worker1"},
		},
	}

	clusterScope := &scope.ClusterScope{
		Cluster: cluster,
	}

	originalDetectClusterStatusStep := detectClusterStatusStep
	originalValidateAddNodeArchitectureStep := validateAddNodeArchitectureStep
	originalPrepareSystemDependenciesStep := prepareSystemDependenciesStep
	originalPrepareNodeSystemStep := prepareNodeSystemStep
	originalInstallNodeStep := installNodeStep
	originalWaitNodesReadyStep := waitNodesReadyStep
	originalConfigureNodesStep := configureNodesStep
	defer func() {
		detectClusterStatusStep = originalDetectClusterStatusStep
		validateAddNodeArchitectureStep = originalValidateAddNodeArchitectureStep
		prepareSystemDependenciesStep = originalPrepareSystemDependenciesStep
		prepareNodeSystemStep = originalPrepareNodeSystemStep
		installNodeStep = originalInstallNodeStep
		waitNodesReadyStep = originalWaitNodesReadyStep
		configureNodesStep = originalConfigureNodesStep
	}()

	detectClusterStatusStep = func(cluster *v1alpha1.Cluster, sshManager scope.SSHManager) (*clusterstatus.ClusterStatus, error) {
		return &clusterstatus.ClusterStatus{
			Exists:  true,
			Version: "v1.30.0+rke2r1",
			Nodes:   map[string]*clusterstatus.NodeInfo{},
		}, nil
	}
	validateAddNodeArchitectureStep = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *clusterstatus.ClusterStatus, multiArch ...bool) error {
		return nil
	}
	prepareSystemDependenciesStep = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error { return nil }
	prepareNodeSystemStep = func(clusterScope *scope.ClusterScope, node *v1alpha1.HostConfig) error { return nil }
	installNodeStep = func(clusterScope *scope.ClusterScope, host *v1alpha1.HostConfig, clusterStatus *clusterstatus.ClusterStatus, packageMode string) error {
		return nil
	}
	waitNodesReadyStep = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *clusterstatus.ClusterStatus) error {
		return nil
	}
	configureNodesStep = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *clusterstatus.ClusterStatus) error {
		return nil
	}

	var buf bytes.Buffer
	oldOutput := logger.Log.Out
	logger.Log.SetOutput(&buf)
	defer logger.Log.SetOutput(oldOutput)

	err := AddSingleNode(clusterScope, "worker1", true)
	if err != nil {
		t.Fatalf("AddSingleNode() error = %v, want nil", err)
	}

	output := buf.String()
	for _, want := range []string{
		"[add-nodes] Validating Node Configuration",
		"[add-nodes] Detecting Cluster Status",
		"[worker1][1/1] Installing RKE2",
		"[add-nodes] Configuring Node",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("AddSingleNode() log output = %q, want substring %q", output, want)
		}
	}
	if strings.Contains(output, "INFO: \n") {
		t.Fatalf("AddSingleNode() log output = %q, want no empty info log lines", output)
	}
}
