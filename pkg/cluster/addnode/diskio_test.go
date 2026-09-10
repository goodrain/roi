package addnode

import (
	"errors"
	"strings"
	"testing"

	clusterstatus "github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

func TestAddNodeDiskIOGateStopsBothEntryPointsBeforeMutation(t *testing.T) {
	logger.InitForTest()
	oldArch, oldClock, oldIO := validateAddNodeArchitectureStep, validateAddNodeClockSkewStep, validateAddNodeDiskIOStep
	oldDetect, oldArtifacts, oldDeps := detectClusterStatusStep, prepareRKE2ArtifactsStep, prepareSystemDependenciesStep
	t.Cleanup(func() {
		validateAddNodeArchitectureStep, validateAddNodeClockSkewStep, validateAddNodeDiskIOStep = oldArch, oldClock, oldIO
		detectClusterStatusStep, prepareRKE2ArtifactsStep, prepareSystemDependenciesStep = oldDetect, oldArtifacts, oldDeps
	})
	validateAddNodeArchitectureStep = func(*scope.ClusterScope, []*v1alpha1.HostConfig, *clusterstatus.ClusterStatus, ...bool) error {
		return nil
	}
	validateAddNodeClockSkewStep = func(*scope.ClusterScope, []*v1alpha1.HostConfig) error { return nil }
	validateAddNodeDiskIOStep = func(*scope.ClusterScope, []*v1alpha1.HostConfig) error { return errors.New("disk IO too slow") }
	mutated := false
	prepareRKE2ArtifactsStep = func(*v1alpha1.Cluster, string, bool) error { mutated = true; return nil }
	prepareSystemDependenciesStep = func(*scope.ClusterScope, []*v1alpha1.HostConfig) error { mutated = true; return nil }
	live := &clusterstatus.ClusterStatus{Exists: true, Nodes: map[string]*clusterstatus.NodeInfo{}}
	detectClusterStatusStep = func(*v1alpha1.Cluster, scope.SSHManager) (*clusterstatus.ClusterStatus, error) { return live, nil }
	cluster := &v1alpha1.Cluster{Hosts: []v1alpha1.HostConfig{{Name: "etcd-new"}}, RoleGroups: v1alpha1.RoleGroups{Etcd: []string{"etcd-new"}}}
	cs := &scope.ClusterScope{Cluster: cluster}
	for _, single := range []bool{false, true} {
		var err error
		if single {
			err = AddSingleNode(cs, "etcd-new", true)
		} else {
			err = AddNodes(cs, []*v1alpha1.HostConfig{&cluster.Hosts[0]}, live, ExecutionOptions{SkipConfirm: true})
		}
		if err == nil || !strings.Contains(err.Error(), "disk IO too slow") || mutated {
			t.Fatalf("single=%v err=%v mutated=%v", single, err, mutated)
		}
	}
}

func TestAddNodeDiskIOOnlyChecksNewEtcdNodes(t *testing.T) {
	cluster := &v1alpha1.Cluster{Hosts: []v1alpha1.HostConfig{{Name: "existing-etcd"}, {Name: "new-worker"}}, RoleGroups: v1alpha1.RoleGroups{Etcd: []string{"existing-etcd"}, Worker: []string{"new-worker"}}}
	// No SSH manager: touching the existing etcd node would fail this check.
	if err := validateAddNodeDiskIO(&scope.ClusterScope{Cluster: cluster}, []*v1alpha1.HostConfig{&cluster.Hosts[1]}); err != nil {
		t.Fatal(err)
	}
}
