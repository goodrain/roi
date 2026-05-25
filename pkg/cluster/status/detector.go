package status

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const (
	// RKE2 kubeconfig path
	KubeconfigPath = "/etc/rancher/rke2/rke2.yaml"

	// RKE2 server token file
	ServerTokenFile = "/var/lib/rancher/rke2/server/node-token"
)

// Detector detects the current cluster status
type Detector struct {
	cluster    *v1alpha1.Cluster
	sshManager scope.SSHManager
}

// NewDetector creates a new cluster status detector
func NewDetector(cluster *v1alpha1.Cluster, sshManager scope.SSHManager) *Detector {
	return &Detector{
		cluster:    cluster,
		sshManager: sshManager,
	}
}

// DetectClusterStatus detects the current cluster status
func (d *Detector) DetectClusterStatus() (*ClusterStatus, error) {
	status := &ClusterStatus{
		Nodes:          make(map[string]*NodeInfo),
		KubeconfigPath: KubeconfigPath,
	}

	// Step 1: Get first master node
	masterHost := d.cluster.GetFirstMaster()
	if masterHost == nil {
		return nil, fmt.Errorf("no master node found in configuration")
	}

	logger.Log.Infof("Connecting to master node: %s", masterHost.Name)
	masterConn, err := d.sshManager.Connect(masterHost)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to master: %w", err)
	}

	masterJoinAddress := joinServerAddress(masterHost)
	status.FirstMasterIP = masterJoinAddress

	// Step 2: Check if cluster exists
	logger.Log.Info("Checking cluster existence...")
	exists, err := d.checkClusterExists(masterConn)
	if err != nil {
		return nil, fmt.Errorf("failed to check cluster: %w", err)
	}

	status.Exists = exists
	if !exists {
		logger.Log.Info("Cluster does not exist")
		return status, nil
	}

	logger.Log.Info("✓ Cluster exists")

	// Step 3: Get Kubernetes version
	version, err := d.getKubernetesVersion(masterConn)
	if err != nil {
		logger.Log.Warnf("Failed to get Kubernetes version: %v", err)
	} else {
		status.Version = version
		logger.Log.Infof("✓ Kubernetes version: %s", version)
	}

	// Step 4: Get node list
	logger.Log.Info("Fetching node list...")
	nodes, err := d.getNodeList(masterConn)
	if err != nil {
		return nil, fmt.Errorf("failed to get node list: %w", err)
	}

	status.Nodes = nodes
	logger.Log.Infof("✓ Found %d nodes in cluster", uniqueNodeCount(nodes))

	d.enrichLiveNodes(status.Nodes)

	// Step 5: Get server token
	logger.Log.Info("Fetching server token...")
	token, err := d.getServerToken(masterConn)
	if err != nil {
		logger.Log.Warnf("Failed to get server token: %v", err)
	} else {
		status.ServerToken = token
		logger.Log.Info("✓ Server token retrieved")
	}

	// Step 6: Get API server endpoint
	status.APIServerEndpoint = fmt.Sprintf("https://%s:9345", masterJoinAddress)

	return status, nil
}

func joinServerAddress(host *v1alpha1.HostConfig) string {
	if host == nil {
		return ""
	}
	if addr := strings.TrimSpace(host.InternalAddress); addr != "" {
		return addr
	}
	return strings.TrimSpace(host.Address)
}

// checkClusterExists checks if the RKE2 cluster exists
func (d *Detector) checkClusterExists(conn scope.SSHConnection) (bool, error) {
	// Check if kubeconfig exists
	cmd := fmt.Sprintf("test -f %s && echo 'exists' || echo 'not_exists'", KubeconfigPath)
	stdout, _, err := conn.RunCommand(cmd)
	if err != nil {
		return false, fmt.Errorf("failed to check kubeconfig: %w", err)
	}

	return strings.TrimSpace(stdout) == "exists", nil
}

// getKubernetesVersion gets the Kubernetes version
func (d *Detector) getKubernetesVersion(conn scope.SSHConnection) (string, error) {
	cmd := fmt.Sprintf("KUBECONFIG=%s /var/lib/rancher/rke2/bin/kubectl version --short 2>/dev/null | grep 'Server Version' | awk '{print $3}'", KubeconfigPath)
	stdout, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		return "", fmt.Errorf("failed to get version: %s", stderr)
	}

	return strings.TrimSpace(stdout), nil
}

// getNodeList gets the list of nodes in the cluster
func (d *Detector) getNodeList(conn scope.SSHConnection) (map[string]*NodeInfo, error) {
	// Get nodes with custom columns: name, version, internal-ip, roles, status
	// Use single quotes around custom-columns to avoid bash syntax errors with JSONPath
	cmd := fmt.Sprintf("KUBECONFIG=%s /var/lib/rancher/rke2/bin/kubectl get nodes -o custom-columns='NAME:.metadata.name,VERSION:.status.nodeInfo.kubeletVersion,INTERNAL-IP:.status.addresses[?(@.type==\"InternalIP\")].address,ROLES:.metadata.labels.node-role\\.kubernetes\\.io/master,STATUS:.status.conditions[?(@.type==\"Ready\")].status' --no-headers", KubeconfigPath)

	stdout, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		return nil, fmt.Errorf("failed to get nodes: %s", stderr)
	}

	nodes := make(map[string]*NodeInfo)

	// Parse output
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	for _, line := range lines {
		if line == "" {
			continue
		}

		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}

		nodeName := fields[0]
		version := fields[1]
		internalIP := fields[2]
		hasRole := fields[3] != "<none>"
		ready := len(fields) >= 5 && fields[4] == "True"

		node := &NodeInfo{
			Name:           nodeName,
			InternalIP:     internalIP,
			KubeletVersion: version,
			Roles:          []string{},
			Registered:     true,
			Ready:          ready,
			RKE2Role:       "unknown",
		}

		// Determine roles
		if hasRole {
			node.Roles = append(node.Roles, "master")
		} else {
			node.Roles = append(node.Roles, "worker")
		}

		// Store by both name and IP
		nodes[nodeName] = node
		nodes[internalIP] = node
	}

	return nodes, nil
}

func (d *Detector) enrichLiveNodes(nodes map[string]*NodeInfo) {
	for _, host := range d.cluster.GetAllHosts() {
		node, ok := nodes[host.Name]
		if !ok && host.InternalAddress != "" {
			node, ok = nodes[host.InternalAddress]
		}
		if !ok {
			continue
		}

		conn, err := d.sshManager.Connect(host)
		if err != nil {
			logger.Log.Warnf("Failed to connect to %s for live role detection: %v", host.Name, err)
			continue
		}

		node.RKE2Role = detectNodeRKE2Role(conn)
	}
}

func detectNodeRKE2Role(conn scope.SSHConnection) string {
	if stdout, _, err := conn.RunCommand("systemctl is-active rke2-server 2>/dev/null"); err == nil && strings.TrimSpace(stdout) == "active" {
		return "server"
	}

	if stdout, _, err := conn.RunCommand("systemctl is-active rke2-agent 2>/dev/null"); err == nil && strings.TrimSpace(stdout) == "active" {
		return "agent"
	}

	return "unknown"
}

func uniqueNodeCount(nodes map[string]*NodeInfo) int {
	seen := make(map[string]struct{}, len(nodes))
	for _, node := range nodes {
		if node == nil || node.Name == "" {
			continue
		}
		seen[node.Name] = struct{}{}
	}
	return len(seen)
}

// getServerToken gets the RKE2 server token for joining nodes
func (d *Detector) getServerToken(conn scope.SSHConnection) (string, error) {
	cmd := fmt.Sprintf("cat %s", ServerTokenFile)
	stdout, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		return "", fmt.Errorf("failed to read token file: %s", stderr)
	}

	return strings.TrimSpace(stdout), nil
}
