package addnode

import (
	"testing"

	clusterstatus "github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
)

func TestCalculateNodeDiffTreatsHostWithoutRolesAsRemoved(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "master1", Address: "10.0.0.10", InternalAddress: "10.0.0.10", User: "root", Password: "secret"},
			{Name: "worker1", Address: "10.0.0.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Master: []string{"master1"},
			Etcd:   []string{"master1"},
		},
	}

	status := &clusterstatus.ClusterStatus{
		Nodes: map[string]*clusterstatus.NodeInfo{
			"master1":   {Name: "master1", InternalIP: "10.0.0.10"},
			"10.0.0.10": {Name: "master1", InternalIP: "10.0.0.10"},
			"worker1":   {Name: "worker1", InternalIP: "10.0.0.11"},
			"10.0.0.11": {Name: "worker1", InternalIP: "10.0.0.11"},
		},
	}

	diff, err := CalculateNodeDiff(cluster, status)
	if err != nil {
		t.Fatalf("CalculateNodeDiff() error = %v", err)
	}

	if len(diff.ExistingNodes) != 1 || diff.ExistingNodes[0].Name != "master1" {
		t.Fatalf("ExistingNodes = %#v, want only master1", diff.ExistingNodes)
	}
	if len(diff.NewNodes) != 0 {
		t.Fatalf("NewNodes = %#v, want empty", diff.NewNodes)
	}
	if len(diff.OrphanedNodes) != 1 || diff.OrphanedNodes[0] != "worker1" {
		t.Fatalf("OrphanedNodes = %#v, want [worker1]", diff.OrphanedNodes)
	}
}

func TestCalculateNodeDiffTreatsNFSOnlyHostAsRemoved(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "master1", Address: "10.0.0.10", InternalAddress: "10.0.0.10", User: "root", Password: "secret"},
			{Name: "worker1", Address: "10.0.0.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Master:    []string{"master1"},
			Etcd:      []string{"master1"},
			NFSServer: []string{"worker1"},
		},
	}

	status := &clusterstatus.ClusterStatus{
		Nodes: map[string]*clusterstatus.NodeInfo{
			"master1":   {Name: "master1", InternalIP: "10.0.0.10"},
			"10.0.0.10": {Name: "master1", InternalIP: "10.0.0.10"},
			"worker1":   {Name: "worker1", InternalIP: "10.0.0.11"},
			"10.0.0.11": {Name: "worker1", InternalIP: "10.0.0.11"},
		},
	}

	diff, err := CalculateNodeDiff(cluster, status)
	if err != nil {
		t.Fatalf("CalculateNodeDiff() error = %v", err)
	}

	if len(diff.ExistingNodes) != 1 || diff.ExistingNodes[0].Name != "master1" {
		t.Fatalf("ExistingNodes = %#v, want only master1", diff.ExistingNodes)
	}
	if len(diff.NewNodes) != 0 {
		t.Fatalf("NewNodes = %#v, want empty", diff.NewNodes)
	}
	if len(diff.OrphanedNodes) != 1 || diff.OrphanedNodes[0] != "worker1" {
		t.Fatalf("OrphanedNodes = %#v, want [worker1]", diff.OrphanedNodes)
	}
}
