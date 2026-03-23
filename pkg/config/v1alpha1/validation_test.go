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
			Version: "v6.6.2",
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
			Version: "v6.6.2",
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
