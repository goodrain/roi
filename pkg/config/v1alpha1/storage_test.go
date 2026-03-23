package v1alpha1

import "testing"

func TestDefaultStorageClassName(t *testing.T) {
	tests := []struct {
		name    string
		storage StorageConfig
		want    string
	}{
		{
			name: "existing storage class",
			storage: StorageConfig{
				ExistingStorageClass: ExistingStorageClassConfig{
					Enabled: true,
					Name:    "ceph-rbd",
				},
			},
			want: "ceph-rbd",
		},
		{
			name: "nfs storage class",
			storage: StorageConfig{
				NFS: NFSConfig{
					Enabled:   true,
					SharePath: "/nfs-data/k8s",
				},
			},
			want: "nfs-storage",
		},
		{
			name:    "local path fallback",
			storage: StorageConfig{},
			want:    "local-path",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cluster := &Cluster{Storage: tt.storage}
			if got := cluster.DefaultStorageClassName(); got != tt.want {
				t.Fatalf("expected %q, got %q", tt.want, got)
			}
		})
	}
}

func TestAutoInferUsesExistingStorageClassForMySQL(t *testing.T) {
	cluster := newValidClusterForValidation()
	cluster.Database.MySQL.Enabled = true
	cluster.Storage.ExistingStorageClass = ExistingStorageClassConfig{
		Enabled: true,
		Name:    "ceph-rbd",
	}

	cluster.ApplyDefaults()
	cluster.AutoInfer()

	if got := cluster.Database.MySQL.Persistence.StorageClass; got != "ceph-rbd" {
		t.Fatalf("expected MySQL storage class to be inferred from existing storage class, got %q", got)
	}
}
