package v1alpha1

import (
	"testing"
)

func TestFindHost(t *testing.T) {
	cluster := &Cluster{
		Spec: ClusterSpec{
			Hosts: []HostConfig{
				{Name: "node1", Address: "192.168.1.10"},
				{Name: "node2", Address: "192.168.1.11"},
			},
		},
	}

	tests := []struct {
		name     string
		hostName string
		wantNil  bool
	}{
		{"find existing host", "node1", false},
		{"find non-existing host", "node3", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host := cluster.FindHost(tt.hostName)
			if (host == nil) != tt.wantNil {
				t.Errorf("FindHost() = %v, wantNil %v", host, tt.wantNil)
			}
		})
	}
}

func TestGetHostsByRole(t *testing.T) {
	cluster := &Cluster{
		Spec: ClusterSpec{
			Hosts: []HostConfig{
				{Name: "node1", Address: "192.168.1.10"},
				{Name: "node2", Address: "192.168.1.11"},
				{Name: "node3", Address: "192.168.1.12"},
			},
			RoleGroups: RoleGroups{
				Master: []string{"node1", "node2"},
				Worker: []string{"node2", "node3"},
			},
		},
	}

	tests := []struct {
		name      string
		role      string
		wantCount int
	}{
		{"get masters", "master", 2},
		{"get workers", "worker", 2},
		{"get non-existing role", "etcd", 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hosts := cluster.GetHostsByRole(tt.role)
			if len(hosts) != tt.wantCount {
				t.Errorf("GetHostsByRole() returned %d hosts, want %d", len(hosts), tt.wantCount)
			}
		})
	}
}

func TestIsSingleNodeMode(t *testing.T) {
	tests := []struct {
		name       string
		hostCount  int
		wantSingle bool
	}{
		{"single node", 1, true},
		{"multi node", 3, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cluster := &Cluster{
				Spec: ClusterSpec{
					Hosts: make([]HostConfig, tt.hostCount),
				},
			}
			if got := cluster.IsSingleNodeMode(); got != tt.wantSingle {
				t.Errorf("IsSingleNodeMode() = %v, want %v", got, tt.wantSingle)
			}
		})
	}
}

func TestGenerateSingleNodeConfig(t *testing.T) {
	config := GenerateSingleNodeConfig("192.168.1.10", "root", "~/.ssh/id_rsa")

	if config == nil {
		t.Fatal("GenerateSingleNodeConfig() returned nil")
	}

	if config.APIVersion != "rainbond.io/v1alpha1" {
		t.Errorf("APIVersion = %v, want rainbond.io/v1alpha1", config.APIVersion)
	}

	if len(config.Spec.Hosts) != 1 {
		t.Errorf("Hosts count = %d, want 1", len(config.Spec.Hosts))
	}

	if config.Spec.Hosts[0].Address != "192.168.1.10" {
		t.Errorf("Host address = %v, want 192.168.1.10", config.Spec.Hosts[0].Address)
	}

	if config.Spec.Registry.Harbor.Enabled {
		t.Error("Harbor should be disabled in single node mode")
	}

	if config.Spec.Database.MySQL.Enabled {
		t.Error("MySQL should be disabled in single node mode")
	}
}
