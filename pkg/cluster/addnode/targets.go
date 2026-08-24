package addnode

import (
	"fmt"

	clusterstatus "github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const nfsClientCheckCommand = "command -v mount.nfs >/dev/null 2>&1 || command -v mount.nfs4 >/dev/null 2>&1"

func SelectTargetNodes(cluster *v1alpha1.Cluster, diff *NodeDiff, nodeNames []string) ([]*v1alpha1.HostConfig, error) {
	return selectTargetNodes(cluster, diff, nodeNames)
}

func selectTargetNodes(cluster *v1alpha1.Cluster, diff *NodeDiff, nodeNames []string) ([]*v1alpha1.HostConfig, error) {
	if cluster == nil {
		return nil, fmt.Errorf("cluster configuration is nil")
	}
	if diff == nil {
		diff = &NodeDiff{}
	}

	available := make(map[string]*v1alpha1.HostConfig, len(diff.NewNodes))
	for _, node := range diff.NewNodes {
		available[node.Name] = node
	}

	targets := make([]*v1alpha1.HostConfig, 0, len(nodeNames))
	for _, nodeName := range nodeNames {
		host := cluster.FindHost(nodeName)
		if host == nil {
			return nil, fmt.Errorf("add target %q was not found in cluster.yaml", nodeName)
		}

		target, ok := available[nodeName]
		if !ok {
			return nil, fmt.Errorf("add target %q is not part of the current new-node diff", nodeName)
		}
		targets = append(targets, target)
	}

	return targets, nil
}

func SelectPruneTargets(cluster *v1alpha1.Cluster, snapshot *clusterstatus.ClusterSnapshot, nodeNames []string) ([]*v1alpha1.HostConfig, error) {
	return selectPruneTargets(cluster, snapshot, nodeNames)
}

func selectPruneTargets(cluster *v1alpha1.Cluster, snapshot *clusterstatus.ClusterSnapshot, nodeNames []string) ([]*v1alpha1.HostConfig, error) {
	if cluster == nil {
		return nil, fmt.Errorf("cluster configuration is nil")
	}
	if snapshot == nil {
		return nil, fmt.Errorf("live cluster snapshot is nil")
	}

	targets := make([]*v1alpha1.HostConfig, 0, len(nodeNames))
	for _, nodeName := range nodeNames {
		host := cluster.FindHost(nodeName)
		if host == nil {
			return nil, fmt.Errorf("prune target %q is missing from cluster.yaml hosts; run prune before removing the host so roi can reuse its SSH credentials", nodeName)
		}
		if cluster.HasRole(nodeName, "etcd") || cluster.HasRole(nodeName, "master") {
			return nil, fmt.Errorf("prune target %q is configured as a control-plane or etcd node; only worker nodes can be pruned", nodeName)
		}
		if cluster.HasRole(nodeName, "nfs-server") {
			return nil, fmt.Errorf("prune target %q is configured as the internal NFS server; migrate shared storage before pruning it", nodeName)
		}

		liveNode, ok := snapshot.Nodes[nodeName]
		if !ok {
			return nil, fmt.Errorf("prune target %q was not found in the live cluster", nodeName)
		}
		switch liveNode.RKE2Role {
		case "agent":
		case "server":
			return nil, fmt.Errorf("prune target %q is an RKE2 server node; only worker agent nodes can be pruned", nodeName)
		default:
			return nil, fmt.Errorf("prune target %q could not be verified as a worker agent (detected RKE2 role %q); check the target SSH address and rke2-agent service", nodeName, liveNode.RKE2Role)
		}

		targets = append(targets, host)
	}

	return targets, nil
}

func validateOfflineExpandPrerequisites(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
	if clusterScope == nil || clusterScope.Cluster == nil {
		return fmt.Errorf("cluster scope is not initialized")
	}
	if len(nodes) == 0 {
		return nil
	}
	if !clusterScope.Cluster.Storage.NFS.Enabled {
		return nil
	}

	for _, node := range nodes {
		conn, err := clusterScope.SSHManager.Connect(node)
		if err != nil {
			return fmt.Errorf("failed to connect to %s for offline prerequisite check: %w", node.Name, err)
		}
		if _, _, err := conn.RunCommand(nfsClientCheckCommand); err != nil {
			return fmt.Errorf("node %s is missing the NFS client dependency required for offline expansion; install nfs-utils or nfs-common before rerunning", node.Name)
		}
	}

	return nil
}
