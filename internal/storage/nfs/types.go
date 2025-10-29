package nfs

// Config represents NFS configuration
type Config struct {
	SharePath         string
	StorageClassName  string
	IsDefaultSC       bool
	ReclaimPolicy     string
	ArchiveOnDelete   bool
}

// ServerStatus represents NFS server status
type ServerStatus struct {
	RpcbindRunning bool
	NfsRunning     bool
	ExportActive   bool
	SharePath      string
	Exports        []string
}
