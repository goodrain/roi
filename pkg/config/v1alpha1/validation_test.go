package v1alpha1

import (
	"strings"
	"testing"
)

func newValidClusterForValidation() *Cluster {
	return &Cluster{
		Hosts: []HostConfig{
			{
				Name:     "master1",
				Address:  "10.0.0.10",
				User:     "root",
				Password: "secret",
			},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"master1"},
			Master: []string{"master1"},
		},
		Rainbond: RainbondConfig{
			Version: "v6.7.0",
		},
	}
}

func TestValidateStorageRejectsExistingStorageClassWithNFS(t *testing.T) {
	cluster := newValidClusterForValidation()
	cluster.Storage.NFS = NFSConfig{
		Enabled:   true,
		SharePath: "/nfs-data/k8s",
	}
	cluster.Storage.ExistingStorageClass = ExistingStorageClassConfig{
		Enabled: true,
		Name:    "ceph-rbd",
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when nfs and existingStorageClass are both enabled")
	}
	if !strings.Contains(err.Error(), "cannot both be enabled") {
		t.Fatalf("expected mutual exclusion error, got %v", err)
	}
}

func TestValidateStorageRequiresExistingStorageClassName(t *testing.T) {
	cluster := newValidClusterForValidation()
	cluster.Storage.ExistingStorageClass = ExistingStorageClassConfig{
		Enabled: true,
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when existingStorageClass name is empty")
	}
	if !strings.Contains(err.Error(), "spec.storage.existingStorageClass.name is required") {
		t.Fatalf("expected missing name error, got %v", err)
	}
}

func newValidClusterForRegistryValidation() *Cluster {
	return &Cluster{
		Hosts: []HostConfig{
			{
				Name:     "master1",
				Address:  "10.0.0.10",
				User:     "root",
				Password: "secret",
			},
			{
				Name:     "worker1",
				Address:  "10.0.0.11",
				User:     "root",
				Password: "secret",
			},
			{
				Name:     "registry1",
				Address:  "10.0.0.12",
				User:     "root",
				Password: "secret",
			},
		},
		RoleGroups: RoleGroups{
			Etcd:     []string{"master1"},
			Master:   []string{"master1"},
			Worker:   []string{"worker1"},
			Registry: []string{"registry1"},
		},
		Rainbond: RainbondConfig{
			Version: "v6.7.0",
		},
	}
}

func TestValidateRegistryRejectsExternalRegistryWithHarbor(t *testing.T) {
	cluster := newValidClusterForRegistryValidation()
	cluster.Registry.Harbor = HarborConfig{
		Enabled: true,
		Version: "v2.11.0",
	}
	cluster.Registry.External = ExternalRegistryConfig{
		Enabled:   true,
		Domain:    "image.image.com",
		Namespace: "admin",
		Username:  "admin",
		Password:  "admin",
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when harbor and external registry are both enabled")
	}
	if !strings.Contains(err.Error(), "spec.registry.harbor.enabled and spec.registry.external.enabled cannot both be enabled") {
		t.Fatalf("expected mutual exclusion error, got %v", err)
	}
}

func TestValidateRegistryRequiresExternalRegistryFields(t *testing.T) {
	cluster := newValidClusterForValidation()
	cluster.Registry.External = ExternalRegistryConfig{
		Enabled: true,
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when external registry fields are missing")
	}
	for _, want := range []string{
		"spec.registry.external.domain is required",
		"spec.registry.external.namespace is required",
		"spec.registry.external.username is required",
		"spec.registry.external.password is required",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("expected error to contain %q, got %v", want, err)
		}
	}
}

func TestValidateRoleGroupsRejectsEvenEtcdCount(t *testing.T) {
	cluster := &Cluster{
		Hosts: []HostConfig{
			{Name: "node1", Address: "10.0.0.1", InternalAddress: "10.0.0.1", User: "root", Password: "secret"},
			{Name: "node2", Address: "10.0.0.2", InternalAddress: "10.0.0.2", User: "root", Password: "secret"},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"node1", "node2"},
			Master: []string{"node1"},
			Worker: []string{"node2"},
		},
		Rainbond: RainbondConfig{Version: "v6.7.0"},
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when etcd count is even")
	}
	if !strings.Contains(err.Error(), "odd number of nodes") {
		t.Fatalf("expected odd etcd validation error, got %v", err)
	}
}

func TestValidateHostsRejectsMissingInternalAddressForMultiNode(t *testing.T) {
	cluster := &Cluster{
		Hosts: []HostConfig{
			{Name: "node1", Address: "10.0.0.1", User: "root", Password: "secret"},
			{Name: "node2", Address: "10.0.0.2", User: "root", Password: "secret"},
			{Name: "node3", Address: "10.0.0.3", User: "root", Password: "secret"},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"node1", "node2", "node3"},
			Master: []string{"node1"},
			Worker: []string{"node2", "node3"},
		},
		Kubernetes: KubernetesConfig{Version: "v1.31.6+rke2r1"},
		Rainbond:   RainbondConfig{Version: "v6.7.0"},
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when internalAddress is missing for multi-node hosts")
	}
	if !strings.Contains(err.Error(), "internalAddress is required") {
		t.Fatalf("expected missing internalAddress error, got %v", err)
	}
}

func TestValidateHostsRejectsDuplicateInternalAddress(t *testing.T) {
	cluster := &Cluster{
		Hosts: []HostConfig{
			{Name: "node1", Address: "10.0.0.1", InternalAddress: "10.0.0.10", User: "root", Password: "secret"},
			{Name: "node2", Address: "10.0.0.2", InternalAddress: "10.0.0.10", User: "root", Password: "secret"},
			{Name: "node3", Address: "10.0.0.3", InternalAddress: "10.0.0.30", User: "root", Password: "secret"},
		},
		RoleGroups: RoleGroups{
			Etcd:   []string{"node1", "node2", "node3"},
			Master: []string{"node1"},
			Worker: []string{"node2", "node3"},
		},
		Kubernetes: KubernetesConfig{Version: "v1.31.6+rke2r1"},
		Rainbond:   RainbondConfig{Version: "v6.7.0"},
	}

	cluster.ApplyDefaults()
	err := cluster.Validate()
	if err == nil {
		t.Fatal("expected validation to fail when internalAddress values are duplicated")
	}
	if !strings.Contains(err.Error(), "duplicate internalAddress") {
		t.Fatalf("expected duplicate internalAddress error, got %v", err)
	}
}
