package addnode

import (
	"github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
)

// NodeDiff represents the difference between config and cluster
type NodeDiff struct {
	// Nodes that need to be added
	NewNodes []*v1alpha1.HostConfig

	// Nodes that already exist in the cluster
	ExistingNodes []*v1alpha1.HostConfig

	// Nodes in cluster but not in config (orphaned)
	OrphanedNodes []string
}

func (d *NodeDiff) NewNodeNames() []string {
	names := make([]string, 0, len(d.NewNodes))
	for _, node := range d.NewNodes {
		names = append(names, node.Name)
	}
	return names
}

func (d *NodeDiff) ExistingNodeNames() []string {
	names := make([]string, 0, len(d.ExistingNodes))
	for _, node := range d.ExistingNodes {
		names = append(names, node.Name)
	}
	return names
}

func (d *NodeDiff) RemovedNodeNames() []string {
	names := make([]string, len(d.OrphanedNodes))
	copy(names, d.OrphanedNodes)
	return names
}

// CalculateNodeDiff calculates the difference between configuration and cluster state
func CalculateNodeDiff(config *v1alpha1.Cluster, clusterStatus *status.ClusterStatus) (*NodeDiff, error) {
	diff := &NodeDiff{
		NewNodes:      make([]*v1alpha1.HostConfig, 0),
		ExistingNodes: make([]*v1alpha1.HostConfig, 0),
		OrphanedNodes: make([]string, 0),
	}

	desiredHosts := make(map[string]*v1alpha1.HostConfig)

	// Iterate through managed hosts in configuration. Hosts kept only for SSH
	// credentials but removed from roleGroups are treated as prune candidates,
	// not as still-desired cluster members.
	for i := range config.Hosts {
		host := &config.Hosts[i]
		if !config.HasKubernetesManagedRole(host.Name) {
			continue
		}
		desiredHosts[host.Name] = host

		// Check if node exists in cluster by name or internal IP
		_, existsByName := clusterStatus.Nodes[host.Name]
		_, existsByIP := clusterStatus.Nodes[host.InternalAddress]

		if existsByName || existsByIP {
			diff.ExistingNodes = append(diff.ExistingNodes, host)
		} else {
			diff.NewNodes = append(diff.NewNodes, host)
		}
	}

	// Check for orphaned nodes (in cluster but not in config)
	configHosts := make(map[string]bool)
	for _, host := range desiredHosts {
		configHosts[host.Name] = true
		configHosts[host.InternalAddress] = true
	}

	// Track unique orphaned nodes (avoid duplicates from name/IP mapping)
	seenOrphaned := make(map[string]bool)
	for nodeName, nodeInfo := range clusterStatus.Nodes {
		if !configHosts[nodeName] && !seenOrphaned[nodeInfo.Name] {
			diff.OrphanedNodes = append(diff.OrphanedNodes, nodeInfo.Name)
			seenOrphaned[nodeInfo.Name] = true
		}
	}

	return diff, nil
}
