package addnode

import (
	"errors"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

func TestCalicoGateStopsBothExpansionEntrypointsBeforeMutation(t *testing.T) {
	logger.InitForTest()
	oldGate, oldDetect, oldPrepare := validateCalicoVersionStep, detectClusterStatusStep, prepareSystemDependenciesStep
	t.Cleanup(func() {
		validateCalicoVersionStep, detectClusterStatusStep, prepareSystemDependenciesStep = oldGate, oldDetect, oldPrepare
	})
	validateCalicoVersionStep = func(*scope.ClusterScope) error { return errors.New("Calico downgrade is not automatic") }
	live := &status.ClusterStatus{Exists: true, Nodes: map[string]*status.NodeInfo{}}
	detectClusterStatusStep = func(*v1alpha1.Cluster, scope.SSHManager) (*status.ClusterStatus, error) { return live, nil }
	prepareSystemDependenciesStep = func(*scope.ClusterScope, []*v1alpha1.HostConfig) error {
		t.Fatal("node changed before Calico validation")
		return nil
	}
	cluster := &v1alpha1.Cluster{Hosts: []v1alpha1.HostConfig{{Name: "new-worker"}}, RoleGroups: v1alpha1.RoleGroups{Worker: []string{"new-worker"}}}
	cs := &scope.ClusterScope{Cluster: cluster}
	for _, single := range []bool{false, true} {
		var err error
		if single {
			err = AddSingleNode(cs, "new-worker", true)
		} else {
			err = AddNodes(cs, []*v1alpha1.HostConfig{&cluster.Hosts[0]}, live, ExecutionOptions{SkipConfirm: true})
		}
		if err == nil || !strings.Contains(err.Error(), "Calico downgrade") {
			t.Fatalf("single=%v: %v", single, err)
		}
	}
}
