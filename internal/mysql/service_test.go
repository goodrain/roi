package mysql

import (
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
)

func newTestClusterForMySQL() *v1alpha1.Cluster {
	return &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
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
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:   []string{"master1"},
			Master: []string{"master1"},
			Worker: []string{"worker1"},
		},
		Rainbond: v1alpha1.RainbondConfig{
			Version: version.RainbondVersion,
		},
	}
}

func TestConvertClusterToMySQLConfigUsesExistingStorageClassByDefault(t *testing.T) {
	cluster := newTestClusterForMySQL()
	cluster.Database.MySQL.Enabled = true
	cluster.Storage.ExistingStorageClass = v1alpha1.ExistingStorageClassConfig{
		Enabled: true,
		Name:    "ceph-rbd",
	}

	config := ConvertClusterToMySQLConfig(cluster)
	if got := config.Persistence.StorageClass; got != "ceph-rbd" {
		t.Fatalf("expected existing storage class, got %q", got)
	}
}

func TestConvertClusterToMySQLConfigIgnoresComponentSpecificStorageClass(t *testing.T) {
	cluster := newTestClusterForMySQL()
	cluster.Database.MySQL.Enabled = true
	cluster.Database.MySQL.Persistence.StorageClass = "mysql-special"
	cluster.Storage.ExistingStorageClass = v1alpha1.ExistingStorageClassConfig{
		Enabled: true,
		Name:    "ceph-rbd",
	}

	config := ConvertClusterToMySQLConfig(cluster)
	if got := config.Persistence.StorageClass; got != "ceph-rbd" {
		t.Fatalf("expected cluster-scoped storage class, got %q", got)
	}
}
