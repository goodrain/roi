package status

// ClusterStatus represents the current state of the cluster
type ClusterStatus struct {
	// Whether the cluster exists
	Exists bool

	// Kubernetes version
	Version string

	// Node information (node name -> node info)
	Nodes map[string]*NodeInfo

	// Path to kubeconfig
	KubeconfigPath string

	// Server token for joining nodes
	ServerToken string

	// API Server endpoint
	APIServerEndpoint string

	// First master node internal address
	FirstMasterIP string
}

// NodeInfo represents information about a single node
type NodeInfo struct {
	Name            string
	InternalIP      string
	ExternalIP      string
	KubeletVersion  string
	Roles           []string // master, worker, etcd
	Registered      bool
	Ready           bool
	RKE2Role        string
	Architecture    string
	Server          bool
	ServerRoleKnown bool
}
