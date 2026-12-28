package roi

import (
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/internal/optimize"
	"github.com/rainbond/rainbond-offline-installer/pkg/cluster/addnode"
	clusterstatus "github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/install"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

func TestFormatAppArmorPlanNotice(t *testing.T) {
	if got := formatAppArmorPlanNotice(nil); got != "" {
		t.Fatalf("formatAppArmorPlanNotice(nil) = %q, want empty", got)
	}

	notice := formatAppArmorPlanNotice([]string{"node1", "node2"})
	for _, want := range []string{
		"node1, node2",
		optimize.AppArmorSysctlKey,
		optimize.AppArmorSysctlFilePath,
		"Security impact",
		"Manual rollback",
		"sudo sysctl -w",
	} {
		if !strings.Contains(notice, want) {
			t.Fatalf("notice missing %q:\n%s", want, notice)
		}
	}
	if strings.Contains(notice, "run 'roi delete'") {
		t.Fatalf("notice must not suggest running 'roi delete' for rollback:\n%s", notice)
	}
}

func TestAppArmorManualRecoveryHint(t *testing.T) {
	hint := optimize.AppArmorManualRecoveryHint([]string{"master1"})
	for _, want := range []string{
		"master1",
		"dmesg",
		"/run/sysctl.d",
		"cmp -s",
		"one by one",
		optimize.AppArmorSysctlKey,
		optimize.AppArmorManagedMarker,
		optimize.AppArmorSysctlFilePath,
		"rke2-server",
	} {
		if !strings.Contains(hint, want) {
			t.Fatalf("hint missing %q:\n%s", want, hint)
		}
	}
}

func TestDeterminePhasesRejectsDisabledStagesInsteadOfFallingBackToPrepareOnly(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	cluster := &v1alpha1.Cluster{
		Storage:  v1alpha1.StorageConfig{NFS: v1alpha1.NFSConfig{Enabled: false}},
		Database: v1alpha1.DatabaseConfig{MySQL: v1alpha1.MySQLConfig{Enabled: false}},
	}

	upStages = "nfs,mysql"
	phases, err := determinePhases(install.ModeProduction, cluster)
	if err == nil {
		t.Fatalf("determinePhases(--stage nfs,mysql with both disabled) = %v, want error", phases)
	}
}

func TestMixedLifecyclePlanSkipsPruneWhenExpandIsCancelled(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upAddNodes = "worker3"
	upPruneNodes = "worker2"

	origAdd := executeAddNodeTargets
	origPrune := executePruneNodeTargets
	defer func() {
		executeAddNodeTargets = origAdd
		executePruneNodeTargets = origPrune
	}()

	pruneCalled := 0
	executeAddNodeTargets = func(*scope.ClusterScope, []*v1alpha1.HostConfig, *clusterstatus.ClusterStatus, install.PackageMode) error {
		return addnode.ErrOperationCancelled
	}
	executePruneNodeTargets = func(*scope.ClusterScope, []*v1alpha1.HostConfig) error {
		pruneCalled++
		return nil
	}

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "master1", Address: "10.0.0.1", InternalAddress: "10.0.0.1"},
			{Name: "worker2", Address: "10.0.0.2", InternalAddress: "10.0.0.2"},
			{Name: "worker3", Address: "10.0.0.3", InternalAddress: "10.0.0.3"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:   []string{"master1"},
			Master: []string{"master1"},
			Worker: []string{"worker2", "worker3"},
		},
	}
	cs := &scope.ClusterScope{Cluster: cluster}
	status := &clusterstatus.ClusterStatus{
		Exists: true,
		Nodes: map[string]*clusterstatus.NodeInfo{
			"master1": {Name: "master1", InternalIP: "10.0.0.1", RKE2Role: "server", Ready: true},
			"worker2": {Name: "worker2", InternalIP: "10.0.0.2", RKE2Role: "agent", Ready: true},
		},
	}
	diff := &addnode.NodeDiff{
		NewNodes: []*v1alpha1.HostConfig{&cluster.Hosts[2]},
	}
	plan := &install.ExecutionPlan{
		Mode: install.PlanMixed,
	}

	if err := executeNodeLifecyclePlan(cs, plan, status, diff, install.PackageModeOnline, "cluster.yaml"); err != nil {
		t.Fatalf("executeNodeLifecyclePlan() error = %v, want nil on user cancel", err)
	}
	if pruneCalled != 0 {
		t.Fatalf("pruneCalled = %d, want 0 when expand is cancelled", pruneCalled)
	}
}
