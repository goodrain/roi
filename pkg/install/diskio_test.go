package install

import (
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/options"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

func TestDirectRKE2PhaseCannotBypassDiskIOGate(t *testing.T) {
	logger.InitForTest()
	e := &Executor{clusterScope: &scope.ClusterScope{
		Cluster: &v1alpha1.Cluster{Hosts: []v1alpha1.HostConfig{{Name: "node1"}}, RoleGroups: v1alpha1.RoleGroups{Etcd: []string{"node1"}, Master: []string{"node1"}}},
		Options: &options.InstallOptions{SkipProductionCheck: true},
	}}
	if err := e.ensureDiskIO(); err == nil || !strings.Contains(err.Error(), "disk IO") {
		t.Fatalf("expected hard IO failure, got %v", err)
	}
	if e.diskIOChecked {
		t.Fatal("failed check was cached")
	}
	if err := e.ExecutePhase("rke2"); err == nil || !strings.Contains(err.Error(), "disk IO") {
		t.Fatalf("RKE2 started without an IO check: %v", err)
	}
}

func TestSuccessfulDiskIOCheckIsNotRepeatedWithinExecutor(t *testing.T) {
	e := &Executor{diskIOChecked: true}
	if err := e.ensureDiskIO(); err != nil {
		t.Fatal(err)
	}
}
