package v1alpha1

import (
	"testing"
)

func TestValidateHosts(t *testing.T) {
	tests := []struct {
		name    string
		cluster *Cluster
		wantErr bool
	}{
		{
			name: "valid single host",
			cluster: &Cluster{
				Spec: ClusterSpec{
					Hosts: []HostConfig{
						{
							Name:           "node1",
							Address:        "192.168.1.10",
							User:           "root",
							PrivateKeyPath: "~/.ssh/id_rsa",
						},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "no hosts",
			cluster: &Cluster{
				Spec: ClusterSpec{
					Hosts: []HostConfig{},
				},
			},
			wantErr: true,
		},
		{
			name: "duplicate host name",
			cluster: &Cluster{
				Spec: ClusterSpec{
					Hosts: []HostConfig{
						{Name: "node1", Address: "192.168.1.10", User: "root", Password: "pass"},
						{Name: "node1", Address: "192.168.1.11", User: "root", Password: "pass"},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "missing authentication",
			cluster: &Cluster{
				Spec: ClusterSpec{
					Hosts: []HostConfig{
						{Name: "node1", Address: "192.168.1.10", User: "root"},
					},
				},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cluster.validateHosts()
			if (err != nil) != tt.wantErr {
				t.Errorf("validateHosts() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidateRoleGroups(t *testing.T) {
	tests := []struct {
		name    string
		cluster *Cluster
		wantErr bool
	}{
		{
			name: "valid role groups",
			cluster: &Cluster{
				Spec: ClusterSpec{
					Hosts: []HostConfig{
						{Name: "node1", Address: "192.168.1.10", User: "root", Password: "pass"},
					},
					RoleGroups: RoleGroups{
						Master: []string{"node1"},
						Etcd:   []string{"node1"},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "no master nodes",
			cluster: &Cluster{
				Spec: ClusterSpec{
					Hosts: []HostConfig{
						{Name: "node1", Address: "192.168.1.10", User: "root", Password: "pass"},
					},
					RoleGroups: RoleGroups{},
				},
			},
			wantErr: true,
		},
		{
			name: "invalid node in role group",
			cluster: &Cluster{
				Spec: ClusterSpec{
					Hosts: []HostConfig{
						{Name: "node1", Address: "192.168.1.10", User: "root", Password: "pass"},
					},
					RoleGroups: RoleGroups{
						Master: []string{"node2"}, // node2 doesn't exist
					},
				},
			},
			wantErr: true,
		},
		{
			name: "multiple NFS servers",
			cluster: &Cluster{
				Spec: ClusterSpec{
					Hosts: []HostConfig{
						{Name: "node1", Address: "192.168.1.10", User: "root", Password: "pass"},
						{Name: "node2", Address: "192.168.1.11", User: "root", Password: "pass"},
					},
					RoleGroups: RoleGroups{
						Master:    []string{"node1"},
						NFSServer: []string{"node1", "node2"}, // Only one allowed
					},
				},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cluster.validateRoleGroups()
			if (err != nil) != tt.wantErr {
				t.Errorf("validateRoleGroups() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		cluster *Cluster
		wantErr bool
	}{
		{
			name: "valid minimal config",
			cluster: &Cluster{
				APIVersion: "rainbond.io/v1alpha1",
				Kind:       "Cluster",
				Metadata:   Metadata{Name: "test-cluster"},
				Spec: ClusterSpec{
					Hosts: []HostConfig{
						{Name: "node1", Address: "192.168.1.10", User: "root", Password: "pass"},
					},
					RoleGroups: RoleGroups{
						Master: []string{"node1"},
					},
					Kubernetes: KubernetesConfig{
						Version: "v1.28.8+rke2r1",
					},
					Rainbond: RainbondConfig{
						Version: "v6.3.4-release",
					},
				},
			},
			wantErr: false,
		},
		{
			name: "invalid API version",
			cluster: &Cluster{
				APIVersion: "v1",
				Kind:       "Cluster",
				Metadata:   Metadata{Name: "test-cluster"},
				Spec: ClusterSpec{
					Hosts: []HostConfig{
						{Name: "node1", Address: "192.168.1.10", User: "root", Password: "pass"},
					},
					RoleGroups: RoleGroups{
						Master: []string{"node1"},
					},
					Kubernetes: KubernetesConfig{
						Version: "v1.28.8+rke2r1",
					},
					Rainbond: RainbondConfig{
						Version: "v6.3.4-release",
					},
				},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cluster.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
