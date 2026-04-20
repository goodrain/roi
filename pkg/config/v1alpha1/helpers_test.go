package v1alpha1

import "testing"

func TestGetAllServerHostsPreservesRoleOrderWithoutDuplicates(t *testing.T) {
	cluster := &Cluster{
		Hosts: []HostConfig{
			{Name: "node-179"},
			{Name: "node-180"},
			{Name: "node-181"},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"node-181", "node-180"},
			Master: []string{"node-180", "node-179"},
		},
	}

	hosts := cluster.GetAllServerHosts()
	if len(hosts) != 3 {
		t.Fatalf("len(GetAllServerHosts()) = %d, want 3", len(hosts))
	}

	got := []string{hosts[0].Name, hosts[1].Name, hosts[2].Name}
	want := []string{"node-181", "node-180", "node-179"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("GetAllServerHosts()[%d] = %q, want %q (full=%v)", i, got[i], want[i], got)
		}
	}
}

func TestGetFirstServerIsDeterministicForFullServerNodes(t *testing.T) {
	cluster := &Cluster{
		Hosts: []HostConfig{
			{Name: "node-179"},
			{Name: "node-180"},
			{Name: "node-181"},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"node-181", "node-180"},
			Master: []string{"node-180", "node-181"},
		},
	}

	first := cluster.GetFirstServer()
	if first == nil {
		t.Fatal("GetFirstServer() = nil, want host")
	}
	if first.Name != "node-181" {
		t.Fatalf("GetFirstServer() = %q, want %q", first.Name, "node-181")
	}
}

func TestGetFirstServerPrefersExplicitBootstrapHost(t *testing.T) {
	cluster := &Cluster{
		Hosts: []HostConfig{
			{Name: "node-179"},
			{Name: "node-180", Bootstrap: true},
			{Name: "node-181"},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"node-181", "node-180", "node-179"},
			Master: []string{"node-181", "node-180", "node-179"},
		},
	}

	first := cluster.GetFirstServer()
	if first == nil {
		t.Fatal("GetFirstServer() = nil, want host")
	}
	if first.Name != "node-180" {
		t.Fatalf("GetFirstServer() = %q, want %q", first.Name, "node-180")
	}
}

func TestGetControlPlaneHostsPreservesRoleOrderWithoutDuplicates(t *testing.T) {
	cluster := &Cluster{
		Hosts: []HostConfig{
			{Name: "node-1"},
			{Name: "node-2"},
			{Name: "node-3"},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"node-2", "node-1"},
			Master: []string{"node-1", "node-3"},
		},
	}

	hosts := cluster.GetControlPlaneHosts()
	if len(hosts) != 3 {
		t.Fatalf("len(GetControlPlaneHosts()) = %d, want 3", len(hosts))
	}

	got := []string{hosts[0].Name, hosts[1].Name, hosts[2].Name}
	want := []string{"node-2", "node-1", "node-3"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("GetControlPlaneHosts()[%d] = %q, want %q (full=%v)", i, got[i], want[i], got)
		}
	}
}
