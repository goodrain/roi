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

// CalculateNodeDiff calculates the difference between configuration and cluster state
func CalculateNodeDiff(config *v1alpha1.Cluster, clusterStatus *status.ClusterStatus) (*NodeDiff, error) {
	diff := &NodeDiff{
		NewNodes:      make([]*v1alpha1.HostConfig, 0),
		ExistingNodes: make([]*v1alpha1.HostConfig, 0),
		OrphanedNodes: make([]string, 0),
	}

	// Iterate through all hosts in configuration
	for i := range config.Hosts {
		host := &config.Hosts[i]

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
	for i := range config.Hosts {
		configHosts[config.Hosts[i].Name] = true
		configHosts[config.Hosts[i].InternalAddress] = true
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
