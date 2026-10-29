package roi

import (
	"errors"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"gopkg.in/yaml.v3"
)

func TestRemovePrunedNodeFromConfigFile(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "cluster.yaml")
	raw := `# keep this comment
hosts:
  - name: master1
    address: 10.0.0.10
    internalAddress: 10.0.0.10
    user: root
    password: secret
  - name: worker1 # remove this host
    address: 10.0.0.11
    internalAddress: 10.0.0.11
    user: root
    password: secret
  - name: worker2
    address: 10.0.0.12
    internalAddress: 10.0.0.12
    user: root
    password: secret
roleGroups:
  etcd: [master1]
  master: [master1]
  worker: [worker1, worker2]
  rbd-gateway: [worker1, worker2]
  rbd-chaos:
    - worker1
    - worker2
rainbond:
  version: ` + version.RainbondVersion + `
`
	if err := os.WriteFile(configPath, []byte(raw), 0600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	if err := removePrunedNodeFromConfigFile(configPath, "worker1"); err != nil {
		t.Fatalf("removePrunedNodeFromConfigFile() error = %v", err)
	}

	updated, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !strings.Contains(string(updated), "# keep this comment") {
		t.Fatalf("updated config lost top-level comment:\n%s", updated)
	}
	if !strings.Contains(string(updated), "# ROI pruned nodes: worker1") {
		t.Fatalf("updated config does not identify the pruned node:\n%s", updated)
	}
	if !strings.Contains(string(updated), "worker2") {
		t.Fatalf("updated config lost worker2:\n%s", updated)
	}

	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Fatalf("config mode = %#o, want %#o", got, 0600)
	}

	cluster, err := v1alpha1.LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if cluster.FindHost("worker1") != nil || cluster.HasRole("worker1", "worker") {
		t.Fatalf("worker1 remains in parsed config: %#v", cluster)
	}
}

func TestRemovePrunedNodeFromConfigFileAccumulatesAuditComment(t *testing.T) {
	configPath := writePruneExecutionConfig(t)
	if err := removePrunedNodeFromConfigFile(configPath, "worker1"); err != nil {
		t.Fatalf("remove worker1: %v", err)
	}
	if err := removePrunedNodeFromConfigFile(configPath, "worker2"); err != nil {
		t.Fatalf("remove worker2: %v", err)
	}

	updated, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !strings.Contains(string(updated), "# ROI pruned nodes: worker1, worker2") {
		t.Fatalf("updated config does not accumulate pruned nodes:\n%s", updated)
	}
	if got := strings.Count(string(updated), "ROI pruned nodes:"); got != 1 {
		t.Fatalf("audit comment count = %d, want 1:\n%s", got, updated)
	}
}

func TestValidatePruneConfigRejectsLastWorker(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "master1", Address: "10.0.0.10", InternalAddress: "10.0.0.10", User: "root", Password: "secret"},
			{Name: "master2", Address: "10.0.0.20", InternalAddress: "10.0.0.20", User: "root", Password: "secret"},
			{Name: "worker1", Address: "10.0.0.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:   []string{"master1"},
			Master: []string{"master1", "master2"},
			Worker: []string{"worker1"},
		},
		Rainbond: v1alpha1.RainbondConfig{Version: version.RainbondVersion},
	}

	err := validatePruneConfig(cluster, []string{"worker1"})
	if err == nil {
		t.Fatal("validatePruneConfig() = nil, want invalid final config error")
	}
	if !strings.Contains(err.Error(), "at least one worker node is required") {
		t.Fatalf("validatePruneConfig() error = %q, want last worker error", err)
	}
}

func TestExecutePruneTargetsUpdatesConfigAfterEachSuccess(t *testing.T) {
	logger.InitForTest()
	configPath := writePruneExecutionConfig(t)
	originalConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	backupPath := configPath + ".before-prune-nodes"
	if err := os.WriteFile(backupPath, []byte("stale backup\n"), 0644); err != nil {
		t.Fatalf("WriteFile(stale backup) error = %v", err)
	}
	cluster, err := v1alpha1.LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	clusterScope := &scope.ClusterScope{Cluster: cluster}
	targets := []*v1alpha1.HostConfig{cluster.FindHost("worker1"), cluster.FindHost("worker2")}

	originalPrune := executePruneNodeTargets
	defer func() { executePruneNodeTargets = originalPrune }()
	calls := 0
	executePruneNodeTargets = func(_ *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
		calls++
		if len(nodes) != 1 {
			t.Fatalf("len(nodes) = %d, want one node per prune call", len(nodes))
		}
		if calls == 2 {
			return errors.New("worker2 prune failed")
		}
		return nil
	}

	err = executePruneTargets(clusterScope, targets, configPath)
	if err == nil || !strings.Contains(err.Error(), "worker2 prune failed") {
		t.Fatalf("executePruneTargets() error = %v, want worker2 failure", err)
	}

	updated, err := v1alpha1.LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig(updated) error = %v", err)
	}
	if updated.FindHost("worker1") != nil {
		t.Fatal("successfully pruned worker1 remains in config file")
	}
	if updated.FindHost("worker2") == nil {
		t.Fatal("failed worker2 was removed from config file")
	}
	if cluster.FindHost("worker1") != nil {
		t.Fatal("successfully pruned worker1 remains in memory")
	}
	if cluster.FindHost("worker2") == nil {
		t.Fatal("failed worker2 was removed from memory")
	}

	backup, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatalf("ReadFile(backup) error = %v", err)
	}
	if string(backup) != string(originalConfig) {
		t.Fatalf("backup does not match the pre-prune config:\ngot:\n%s\nwant:\n%s", backup, originalConfig)
	}
	backupInfo, err := os.Stat(backupPath)
	if err != nil {
		t.Fatalf("Stat(backup) error = %v", err)
	}
	if got := backupInfo.Mode().Perm(); got != 0600 {
		t.Fatalf("backup mode = %#o, want %#o", got, 0600)
	}

	activeConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile(active config) error = %v", err)
	}
	if !strings.Contains(string(activeConfig), "# ROI pruned nodes: worker1") {
		t.Fatalf("active config does not identify successful worker1 prune:\n%s", activeConfig)
	}
	if strings.Contains(string(activeConfig), "# ROI pruned nodes: worker1, worker2") {
		t.Fatalf("active config identifies failed worker2 as pruned:\n%s", activeConfig)
	}
}

func TestExecutePruneTargetsKeepsConfigWhenPruneFails(t *testing.T) {
	logger.InitForTest()
	configPath := writePruneExecutionConfig(t)
	originalConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	cluster, err := v1alpha1.LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	clusterScope := &scope.ClusterScope{Cluster: cluster}
	target := cluster.FindHost("worker1")

	originalPrune := executePruneNodeTargets
	defer func() { executePruneNodeTargets = originalPrune }()
	executePruneNodeTargets = func(_ *scope.ClusterScope, _ []*v1alpha1.HostConfig) error {
		return errors.New("remote RKE2 uninstall failed")
	}

	err = executePruneTargets(clusterScope, []*v1alpha1.HostConfig{target}, configPath)
	if err == nil || !strings.Contains(err.Error(), "remote RKE2 uninstall failed") {
		t.Fatalf("executePruneTargets() error = %v, want remote cleanup failure", err)
	}

	activeConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile(active config) error = %v", err)
	}
	if string(activeConfig) != string(originalConfig) {
		t.Fatalf("active config changed after failed prune:\ngot:\n%s\nwant:\n%s", activeConfig, originalConfig)
	}
	if cluster.FindHost("worker1") == nil || !cluster.HasRole("worker1", "worker") {
		t.Fatalf("worker1 was removed from in-memory config after failed prune: %#v", cluster)
	}

	backup, err := os.ReadFile(configPath + ".before-prune-nodes")
	if err != nil {
		t.Fatalf("ReadFile(backup) error = %v", err)
	}
	if string(backup) != string(originalConfig) {
		t.Fatalf("backup does not match original config:\ngot:\n%s\nwant:\n%s", backup, originalConfig)
	}
}

func TestExecutePruneTargetsUsesStableTargetSnapshots(t *testing.T) {
	logger.InitForTest()
	configPath := writePruneExecutionConfig(t)
	cluster, err := v1alpha1.LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	clusterScope := &scope.ClusterScope{Cluster: cluster}
	targets := []*v1alpha1.HostConfig{cluster.FindHost("worker1"), cluster.FindHost("worker2")}

	originalPrune := executePruneNodeTargets
	defer func() { executePruneNodeTargets = originalPrune }()
	var pruned []string
	executePruneNodeTargets = func(_ *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
		pruned = append(pruned, nodes[0].Name)
		return nil
	}

	if err := executePruneTargets(clusterScope, targets, configPath); err != nil {
		t.Fatalf("executePruneTargets() error = %v", err)
	}
	if got, want := strings.Join(pruned, ","), "worker1,worker2"; got != want {
		t.Fatalf("pruned nodes = %q, want %q", got, want)
	}

	updated, err := v1alpha1.LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig(updated) error = %v", err)
	}
	if updated.FindHost("worker1") != nil || updated.FindHost("worker2") != nil {
		t.Fatalf("successfully pruned nodes remain in config: %#v", updated.Hosts)
	}
	if updated.FindHost("worker3") == nil {
		t.Fatal("unselected worker3 was removed from config")
	}

	activeConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile(active config) error = %v", err)
	}
	if !strings.Contains(string(activeConfig), "# ROI pruned nodes: worker1, worker2") {
		t.Fatalf("active config does not identify both pruned nodes:\n%s", activeConfig)
	}
}

func TestExecutePruneTargetsRejectsInvalidContext(t *testing.T) {
	if err := executePruneTargets(nil, nil, "cluster.yaml"); err == nil {
		t.Fatal("executePruneTargets() = nil, want cluster scope error")
	}
	clusterScope := &scope.ClusterScope{Cluster: &v1alpha1.Cluster{}}
	if err := executePruneTargets(clusterScope, nil, ""); err == nil {
		t.Fatal("executePruneTargets() = nil, want config path error")
	}
	if err := executePruneTargets(clusterScope, []*v1alpha1.HostConfig{nil}, "cluster.yaml"); err == nil {
		t.Fatal("executePruneTargets() = nil, want nil target error")
	}
}

func TestExecutePruneTargetsDoesNotPruneWhenBackupFails(t *testing.T) {
	logger.InitForTest()
	configPath := writePruneExecutionConfig(t)
	cluster, err := v1alpha1.LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	clusterScope := &scope.ClusterScope{Cluster: cluster}
	target := cluster.FindHost("worker1")

	originalPrune := executePruneNodeTargets
	defer func() { executePruneNodeTargets = originalPrune }()
	pruneCalled := false
	executePruneNodeTargets = func(_ *scope.ClusterScope, _ []*v1alpha1.HostConfig) error {
		pruneCalled = true
		return nil
	}

	err = executePruneTargets(clusterScope, []*v1alpha1.HostConfig{target}, filepath.Join(t.TempDir(), "missing.yaml"))
	if err == nil {
		t.Fatal("executePruneTargets() = nil, want backup error")
	}
	if !strings.Contains(err.Error(), "create pre-prune config backup") {
		t.Fatalf("executePruneTargets() error = %q, want pre-prune backup guidance", err)
	}
	if pruneCalled {
		t.Fatal("prune was executed even though config backup failed")
	}
}

func TestRemovePrunedNodeFromConfigFileRejectsInvalidInput(t *testing.T) {
	t.Run("missing file", func(t *testing.T) {
		if err := removePrunedNodeFromConfigFile(filepath.Join(t.TempDir(), "missing.yaml"), "worker1"); err == nil {
			t.Fatal("removePrunedNodeFromConfigFile() = nil, want read error")
		}
	})

	t.Run("invalid yaml", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "cluster.yaml")
		if err := os.WriteFile(path, []byte("hosts: ["), 0600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		if err := removePrunedNodeFromConfigFile(path, "worker1"); err == nil {
			t.Fatal("removePrunedNodeFromConfigFile() = nil, want parse error")
		}
	})

	t.Run("non mapping document", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "cluster.yaml")
		if err := os.WriteFile(path, []byte("[]\n"), 0600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		if err := removePrunedNodeFromConfigFile(path, "worker1"); err == nil {
			t.Fatal("removePrunedNodeFromConfigFile() = nil, want top-level mapping error")
		}
	})
}

func TestPruneConfigNodeHelpersIgnoreMissingSections(t *testing.T) {
	removeNodesFromClusterConfig(nil, []string{"worker1"})
	removeNodesFromClusterConfig(&v1alpha1.Cluster{}, nil)
	removeHostNode(nil, "worker1")
	removeRoleReferences(nil, "worker1")

	document := &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	if err := writeYAMLDocumentAtomic(filepath.Join(t.TempDir(), "missing", "cluster.yaml"), document, 0600); err == nil {
		t.Fatal("writeYAMLDocumentAtomic() = nil, want missing directory error")
	}
}

func writePruneExecutionConfig(t *testing.T) string {
	t.Helper()
	configPath := filepath.Join(t.TempDir(), "cluster.yaml")
	raw := `hosts:
  - name: master1
    address: 10.0.0.10
    internalAddress: 10.0.0.10
    user: root
    password: secret
  - name: worker1
    address: 10.0.0.11
    internalAddress: 10.0.0.11
    user: root
    password: secret
  - name: worker2
    address: 10.0.0.12
    internalAddress: 10.0.0.12
    user: root
    password: secret
  - name: worker3
    address: 10.0.0.13
    internalAddress: 10.0.0.13
    user: root
    password: secret
roleGroups:
  etcd: [master1]
  master: [master1]
  worker: [worker1, worker2, worker3]
  rbd-gateway: [worker1]
  rbd-chaos: [worker1]
rainbond:
  version: ` + version.RainbondVersion + `
`
	if err := os.WriteFile(configPath, []byte(raw), 0600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	return configPath
}
