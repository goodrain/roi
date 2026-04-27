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
					StorageClass: NFSSCConfig{
						Enabled: true,
					},
				},
			},
			want: "nfs-storage",
		},
		{
			name: "nfs without provisioned storage class falls back to local path",
			storage: StorageConfig{
				NFS: NFSConfig{
					Enabled:   true,
					SharePath: "/nfs-data/k8s",
				},
			},
			want: "local-path",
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

func TestHasSharedStorageClassIgnoresNFSWithoutProvisionerStorageClass(t *testing.T) {
	cluster := &Cluster{
		Storage: StorageConfig{
			NFS: NFSConfig{
				Enabled:   true,
				SharePath: "/nfs-data/k8s",
			},
		},
	}

	if cluster.HasSharedStorageClass() {
		t.Fatal("expected NFS without storageClass.enabled to not count as a shared StorageClass source")
	}
}

func TestAutoInferDoesNotPopulateMySQLStorageClassFromExistingStorageClass(t *testing.T) {
	cluster := newValidClusterForValidation()
	cluster.Database.MySQL.Enabled = true
	cluster.Storage.ExistingStorageClass = ExistingStorageClassConfig{
		Enabled: true,
		Name:    "ceph-rbd",
	}

	cluster.ApplyDefaults()
	cluster.AutoInfer()

	if got := cluster.Database.MySQL.Persistence.StorageClass; got != "" {
		t.Fatalf("expected MySQL storage class to stay empty, got %q", got)
	}
}

func TestAutoInferDoesNotUseNFSWhenProvisionerStorageClassDisabled(t *testing.T) {
	cluster := newValidClusterForValidation()
	cluster.Database.MySQL.Enabled = true
	cluster.Storage.NFS = NFSConfig{
		Enabled:   true,
		SharePath: "/nfs-data/k8s",
	}

	cluster.ApplyDefaults()
	cluster.AutoInfer()

	if got := cluster.Database.MySQL.Persistence.StorageClass; got != "" {
		t.Fatalf("expected MySQL storage class to stay empty when NFS storageClass is disabled, got %q", got)
	}
}

func TestAutoInferDoesNotPopulateMySQLStorageClassFromNFSStorageClass(t *testing.T) {
	cluster := newValidClusterForValidation()
	cluster.Database.MySQL.Enabled = true
	cluster.Storage.NFS = NFSConfig{
		Enabled:   true,
		SharePath: "/nfs-data/k8s",
		StorageClass: NFSSCConfig{
			Enabled: true,
		},
	}

	cluster.ApplyDefaults()
	cluster.AutoInfer()

	if got := cluster.Database.MySQL.Persistence.StorageClass; got != "" {
		t.Fatalf("expected MySQL storage class to stay empty, got %q", got)
	}
}
