package v1alpha1

const (
	DefaultNFSStorageClassName   = "nfs-storage"
	DefaultLocalStorageClassName = "local-path"
)

// DefaultStorageClassName returns the storage class implied by the cluster config.
func (c *Cluster) DefaultStorageClassName() string {
	if c.Storage.ExistingStorageClass.Enabled && c.Storage.ExistingStorageClass.Name != "" {
		return c.Storage.ExistingStorageClass.Name
	}
	if c.Storage.NFS.Enabled && c.Storage.NFS.StorageClass.Enabled {
		return DefaultNFSStorageClassName
	}
	return DefaultLocalStorageClassName
}

// HasSharedStorageClass reports whether a shared storage class source is configured.
func (c *Cluster) HasSharedStorageClass() bool {
	return c.Storage.ExistingStorageClass.Enabled || (c.Storage.NFS.Enabled && c.Storage.NFS.StorageClass.Enabled)
}
