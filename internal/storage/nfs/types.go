package nfs

// Config represents NFS configuration
type Config struct {
	SharePath        string
	StorageClassName string
	SCEnabled        bool
}

// ServerStatus represents NFS server status
type ServerStatus struct {
	RpcbindRunning bool
	NfsRunning     bool
	ExportActive   bool
	SharePath      string
	Exports        []string
}
