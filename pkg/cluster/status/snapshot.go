package status

type ClusterSnapshot struct {
	Exists            bool
	KubernetesVersion string
	FirstMaster       string
	Nodes             map[string]LiveNode
}

type LiveNode struct {
	Name            string
	InternalIP      string
	Registered      bool
	Ready           bool
	RKE2Role        string
	Architecture    string
	Server          bool
	ServerRoleKnown bool
}

func (s *ClusterStatus) Snapshot() *ClusterSnapshot {
	snapshot := &ClusterSnapshot{
		Exists:            s.Exists,
		KubernetesVersion: s.Version,
		FirstMaster:       s.FirstMasterIP,
		Nodes:             make(map[string]LiveNode),
	}

	seen := make(map[string]struct{})
	for _, node := range s.Nodes {
		if _, ok := seen[node.Name]; ok {
			continue
		}
		seen[node.Name] = struct{}{}
		snapshot.Nodes[node.Name] = LiveNode{
			Name:            node.Name,
			InternalIP:      node.InternalIP,
			Registered:      node.Registered,
			Ready:           node.Ready,
			RKE2Role:        node.RKE2Role,
			Architecture:    node.Architecture,
			Server:          node.Server,
			ServerRoleKnown: node.ServerRoleKnown,
		}
	}

	return snapshot
}
