package roi

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"gopkg.in/yaml.v3"
)

func executePruneTargets(clusterScope *scope.ClusterScope, targets []*v1alpha1.HostConfig, configPath string) error {
	if clusterScope == nil || clusterScope.Cluster == nil {
		return fmt.Errorf("cluster scope is not initialized")
	}
	if configPath == "" {
		return fmt.Errorf("cluster config path is required for prune")
	}

	targetCopies := make([]v1alpha1.HostConfig, len(targets))
	nodeNames := make([]string, 0, len(targets))
	for i, target := range targets {
		if target == nil {
			return fmt.Errorf("prune target is nil")
		}
		targetCopies[i] = *target
		nodeNames = append(nodeNames, targetCopies[i].Name)
	}
	if err := validatePruneConfig(clusterScope.Cluster, nodeNames); err != nil {
		return err
	}
	backupPath, err := createPruneConfigBackup(configPath)
	if err != nil {
		return fmt.Errorf("create pre-prune config backup: %w", err)
	}
	logger.Log.Success("Configuration backed up to %s", backupPath)

	for i := range targetCopies {
		target := &targetCopies[i]
		nodeName := target.Name
		if err := executePruneNodeTargets(clusterScope, []*v1alpha1.HostConfig{target}); err != nil {
			return err
		}
		if err := removePrunedNodeFromConfigFile(configPath, nodeName); err != nil {
			return fmt.Errorf("node %q was pruned but cluster.yaml could not be updated: %w; remove the node from hosts and roleGroups manually", nodeName, err)
		}
		removeNodesFromClusterConfig(clusterScope.Cluster, []string{nodeName})
		logger.Log.Success("[%s] removed from %s", nodeName, configPath)
	}

	return nil
}

func createPruneConfigBackup(configPath string) (string, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return "", fmt.Errorf("read cluster config: %w", err)
	}
	info, err := os.Stat(configPath)
	if err != nil {
		return "", fmt.Errorf("stat cluster config: %w", err)
	}

	backupPath := configPath + ".before-prune-nodes"
	if err := writeBytesAtomic(backupPath, data, info.Mode().Perm()); err != nil {
		return "", fmt.Errorf("write %s: %w", backupPath, err)
	}
	return backupPath, nil
}

func validatePruneConfig(cluster *v1alpha1.Cluster, nodeNames []string) error {
	if cluster == nil {
		return fmt.Errorf("cluster configuration is nil")
	}

	candidate := cloneClusterForPrune(cluster)
	removeNodesFromClusterConfig(candidate, nodeNames)
	if err := candidate.Validate(); err != nil {
		return fmt.Errorf("pruning nodes would leave cluster.yaml invalid: %w", err)
	}
	return nil
}

func cloneClusterForPrune(cluster *v1alpha1.Cluster) *v1alpha1.Cluster {
	clone := *cluster
	clone.Hosts = append([]v1alpha1.HostConfig(nil), cluster.Hosts...)
	clone.RoleGroups.Etcd = append([]string(nil), cluster.RoleGroups.Etcd...)
	clone.RoleGroups.Master = append([]string(nil), cluster.RoleGroups.Master...)
	clone.RoleGroups.Worker = append([]string(nil), cluster.RoleGroups.Worker...)
	clone.RoleGroups.NFSServer = append([]string(nil), cluster.RoleGroups.NFSServer...)
	clone.RoleGroups.RbdGateway = append([]string(nil), cluster.RoleGroups.RbdGateway...)
	clone.RoleGroups.RbdChaos = append([]string(nil), cluster.RoleGroups.RbdChaos...)
	return &clone
}

func removeNodesFromClusterConfig(cluster *v1alpha1.Cluster, nodeNames []string) {
	if cluster == nil || len(nodeNames) == 0 {
		return
	}

	removed := make(map[string]struct{}, len(nodeNames))
	for _, nodeName := range nodeNames {
		removed[nodeName] = struct{}{}
	}

	hosts := cluster.Hosts[:0]
	for _, host := range cluster.Hosts {
		if _, ok := removed[host.Name]; !ok {
			hosts = append(hosts, host)
		}
	}
	cluster.Hosts = hosts
	cluster.RoleGroups.Etcd = filterNodeNames(cluster.RoleGroups.Etcd, removed)
	cluster.RoleGroups.Master = filterNodeNames(cluster.RoleGroups.Master, removed)
	cluster.RoleGroups.Worker = filterNodeNames(cluster.RoleGroups.Worker, removed)
	cluster.RoleGroups.NFSServer = filterNodeNames(cluster.RoleGroups.NFSServer, removed)
	cluster.RoleGroups.RbdGateway = filterNodeNames(cluster.RoleGroups.RbdGateway, removed)
	cluster.RoleGroups.RbdChaos = filterNodeNames(cluster.RoleGroups.RbdChaos, removed)
}

func filterNodeNames(nodes []string, removed map[string]struct{}) []string {
	filtered := nodes[:0]
	for _, nodeName := range nodes {
		if _, ok := removed[nodeName]; !ok {
			filtered = append(filtered, nodeName)
		}
	}
	return filtered
}

func removePrunedNodeFromConfigFile(configPath, nodeName string) error {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("read cluster config: %w", err)
	}
	info, err := os.Stat(configPath)
	if err != nil {
		return fmt.Errorf("stat cluster config: %w", err)
	}

	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return fmt.Errorf("parse cluster config: %w", err)
	}
	if len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return fmt.Errorf("cluster config must contain a top-level mapping")
	}

	root := document.Content[0]
	removeHostNode(findMappingValue(root, "hosts"), nodeName)
	removeRoleReferences(findMappingValue(root, "roleGroups"), nodeName)
	addPrunedNodeAuditComment(root, nodeName)

	if err := writeYAMLDocumentAtomic(configPath, &document, info.Mode().Perm()); err != nil {
		return fmt.Errorf("write cluster config: %w", err)
	}
	return nil
}

const prunedNodesCommentPrefix = "# ROI pruned nodes:"

func addPrunedNodeAuditComment(root *yaml.Node, nodeName string) {
	if root == nil || nodeName == "" {
		return
	}

	commentNode := root
	if root.Kind == yaml.MappingNode && len(root.Content) > 0 {
		commentNode = root.Content[0]
		if root.HeadComment != "" {
			if commentNode.HeadComment == "" {
				commentNode.HeadComment = root.HeadComment
			} else {
				commentNode.HeadComment = root.HeadComment + "\n" + commentNode.HeadComment
			}
			root.HeadComment = ""
		}
	}

	lines := strings.Split(commentNode.HeadComment, "\n")
	for i, line := range lines {
		normalized := strings.TrimSpace(line)
		if !strings.HasPrefix(normalized, prunedNodesCommentPrefix) {
			continue
		}

		nodes := splitCommentNodeNames(strings.TrimSpace(strings.TrimPrefix(normalized, prunedNodesCommentPrefix)))
		for _, existing := range nodes {
			if existing == nodeName {
				return
			}
		}
		nodes = append(nodes, nodeName)
		lines[i] = prunedNodesCommentPrefix + " " + strings.Join(nodes, ", ")
		commentNode.HeadComment = strings.Join(lines, "\n")
		return
	}

	comment := prunedNodesCommentPrefix + " " + nodeName
	if strings.TrimSpace(commentNode.HeadComment) == "" {
		commentNode.HeadComment = comment
		return
	}
	commentNode.HeadComment += "\n" + comment
}

func splitCommentNodeNames(raw string) []string {
	if raw == "" {
		return nil
	}
	nodes := make([]string, 0)
	for _, item := range strings.Split(raw, ",") {
		if nodeName := strings.TrimSpace(item); nodeName != "" {
			nodes = append(nodes, nodeName)
		}
	}
	return nodes
}

func removeHostNode(hosts *yaml.Node, nodeName string) {
	if hosts == nil || hosts.Kind != yaml.SequenceNode {
		return
	}
	filtered := hosts.Content[:0]
	for _, host := range hosts.Content {
		name := findMappingValue(host, "name")
		if name == nil || name.Value != nodeName {
			filtered = append(filtered, host)
		}
	}
	hosts.Content = filtered
}

func removeRoleReferences(roleGroups *yaml.Node, nodeName string) {
	if roleGroups == nil || roleGroups.Kind != yaml.MappingNode {
		return
	}
	for i := 1; i < len(roleGroups.Content); i += 2 {
		roleNodes := roleGroups.Content[i]
		if roleNodes.Kind != yaml.SequenceNode {
			continue
		}
		filtered := roleNodes.Content[:0]
		for _, roleNode := range roleNodes.Content {
			if roleNode.Value != nodeName {
				filtered = append(filtered, roleNode)
			}
		}
		roleNodes.Content = filtered
	}
}

func writeYAMLDocumentAtomic(path string, document *yaml.Node, perm os.FileMode) error {
	return writeFileAtomic(path, perm, func(temp *os.File) error {
		encoder := yaml.NewEncoder(temp)
		encoder.SetIndent(2)
		if err := encoder.Encode(document); err != nil {
			encoder.Close()
			return err
		}
		return encoder.Close()
	})
}

func writeBytesAtomic(path string, data []byte, perm os.FileMode) error {
	return writeFileAtomic(path, perm, func(temp *os.File) error {
		n, err := temp.Write(data)
		if err != nil {
			return err
		}
		if n != len(data) {
			return io.ErrShortWrite
		}
		return nil
	})
}

func writeFileAtomic(path string, perm os.FileMode, write func(*os.File) error) error {
	temp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	closed := false
	defer func() {
		if !closed {
			temp.Close()
		}
		os.Remove(tempPath)
	}()

	if err := temp.Chmod(perm); err != nil {
		return err
	}
	if err := write(temp); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	err = temp.Close()
	closed = true
	if err != nil {
		return err
	}
	return os.Rename(tempPath, path)
}
