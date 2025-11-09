package rke2

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// Service provides RKE2 installation service using the new implementation
type Service struct {
	cluster   *v1alpha1.Cluster
	installer *Installer
}

// NewService creates a new RKE2 service
func NewService(cluster *v1alpha1.Cluster) *Service {
	version := cluster.Kubernetes.Version
	if version == "" {
		version = RKE2DefaultVersion
	}

	// Determine mirror URL based on configuration (used only for checksum file fallback)
	mirrorBaseURL := getMirrorURL(cluster.Kubernetes.Mirror)

	installer := NewInstallerWithMirror(version, RKE2DefaultToken, mirrorBaseURL)

	// Use minimal config for single-node mode
	if cluster.IsSingleNodeMode() {
		logger.Log.Info("Single-node mode detected, using minimal RKE2 configuration")
		installer.SetServerConfig(NewMinimalServerConfig(RKE2DefaultToken))
	}

	return &Service{
		cluster:   cluster,
		installer: installer,
	}
}

// getMirrorURL returns the base URL for RKE2 downloads based on mirror setting
func getMirrorURL(mirror string) string {
	switch mirror {
	case "cn":
		return RKE2BinaryURLCN
	case "official":
		return RKE2BinaryURLOfficial
	default:
		// Default to cn if not specified (matches loader.go defaults)
		return RKE2BinaryURLCN
	}
}

// PrepareLocal prepares local files
func (s *Service) PrepareLocal() error {
	logger.Log.Info("Preparing RKE2 installation files...")
	return s.installer.PrepareLocal()
}

// InstallFirstServer installs RKE2 on the first server node
func (s *Service) InstallFirstServer(conn scope.SSHConnection, hostConfig *v1alpha1.HostConfig) error {
	logger.Log.Info("Installing RKE2 on first server...")

	// Type assert to get concrete implementation
	connImpl, ok := conn.(*scope.SSHConnectionImpl)
	if !ok {
		return fmt.Errorf("connection is not *scope.SSHConnectionImpl")
	}

	// Create adapter
	adapter := NewConnection(connImpl, hostConfig.Name)

	// Install
	if err := s.installer.InstallServer(adapter, true, hostConfig.Name, hostConfig.InternalAddress, hostConfig.Address); err != nil {
		return fmt.Errorf("failed to install first server: %w", err)
	}

	// Copy kubeconfig
	if err := s.installer.CopyKubeconfig(adapter); err != nil {
		logger.Log.Warnf("Failed to copy kubeconfig: %v", err)
		// Not fatal
	}

	logger.Log.Info("First server installed successfully")
	return nil
}

// InstallAdditionalServer installs RKE2 on additional server nodes
func (s *Service) InstallAdditionalServer(conn scope.SSHConnection, hostConfig *v1alpha1.HostConfig, serverURL string) error {
	logger.Log.Info("Installing RKE2 on additional server...")

	// Type assert to get concrete implementation
	connImpl, ok := conn.(*scope.SSHConnectionImpl)
	if !ok {
		return fmt.Errorf("connection is not *scope.SSHConnectionImpl")
	}

	// Update server config with server URL (for joining existing cluster)
	s.installer.serverConfig.Server = serverURL

	// Create adapter
	adapter := NewConnection(connImpl, hostConfig.Name)

	// Install
	if err := s.installer.InstallServer(adapter, false, hostConfig.Name, hostConfig.InternalAddress, hostConfig.Address); err != nil {
		return fmt.Errorf("failed to install additional server: %w", err)
	}

	logger.Log.Info("Additional server installed successfully")
	return nil
}

// InstallAgent installs RKE2 agent on worker nodes
func (s *Service) InstallAgent(conn scope.SSHConnection, hostConfig *v1alpha1.HostConfig, serverURL string) error {
	logger.Log.Info("Installing RKE2 agent...")

	// Type assert to get concrete implementation
	connImpl, ok := conn.(*scope.SSHConnectionImpl)
	if !ok {
		return fmt.Errorf("connection is not *scope.SSHConnectionImpl")
	}

	// Create adapter
	adapter := NewConnection(connImpl, hostConfig.Name)

	// Install
	if err := s.installer.InstallAgent(adapter, serverURL, hostConfig.Name, hostConfig.InternalAddress, hostConfig.Address); err != nil {
		return fmt.Errorf("failed to install agent: %w", err)
	}

	logger.Log.Info("Agent installed successfully")
	return nil
}

// GetToken retrieves the join token from a server
func (s *Service) GetToken(conn scope.SSHConnection, host string) (string, error) {
	// Type assert to get concrete implementation
	connImpl, ok := conn.(*scope.SSHConnectionImpl)
	if !ok {
		return "", fmt.Errorf("connection is not *scope.SSHConnectionImpl")
	}

	adapter := NewConnection(connImpl, host)

	token, err := s.installer.GetToken(adapter)
	if err != nil {
		return "", fmt.Errorf("failed to get token: %w", err)
	}

	return token, nil
}

// GetStatus gets cluster status from a host
func (s *Service) GetStatus(conn scope.SSHConnection, host string) (*ClusterStatus, error) {
	// Type assert to get concrete implementation
	connImpl, ok := conn.(*scope.SSHConnectionImpl)
	if !ok {
		return nil, fmt.Errorf("connection is not *scope.SSHConnectionImpl")
	}

	adapter := NewConnection(connImpl, host)

	status, err := GetStatus(adapter)
	if err != nil {
		return nil, fmt.Errorf("failed to get status: %w", err)
	}

	return status, nil
}

// WaitForReady waits for the cluster to be ready
func (s *Service) WaitForReady(conn scope.SSHConnection, host string) error {
	logger.Log.Info("Waiting for cluster to be ready...")

	// Type assert to get concrete implementation
	connImpl, ok := conn.(*scope.SSHConnectionImpl)
	if !ok {
		return fmt.Errorf("connection is not *scope.SSHConnectionImpl")
	}

	adapter := NewConnection(connImpl, host)

	expectedNodes := s.getTotalNodeCount()
	if err := WaitForNodes(adapter, expectedNodes, 600); err != nil {
		return fmt.Errorf("failed waiting for cluster: %w", err)
	}

	logger.Log.Info("Cluster is ready!")
	return nil
}

// CheckHealth performs health checks
func (s *Service) CheckHealth(conn scope.SSHConnection, host string) error {
	// Type assert to get concrete implementation
	connImpl, ok := conn.(*scope.SSHConnectionImpl)
	if !ok {
		return fmt.Errorf("connection is not *scope.SSHConnectionImpl")
	}

	adapter := NewConnection(connImpl, host)

	return CheckHealth(adapter)
}

// LabelNode adds labels to a node
func (s *Service) LabelNode(conn scope.SSHConnection, host string, nodeName string, labels map[string]string) error {
	// Type assert to get concrete implementation
	connImpl, ok := conn.(*scope.SSHConnectionImpl)
	if !ok {
		return fmt.Errorf("connection is not *scope.SSHConnectionImpl")
	}

	adapter := NewConnection(connImpl, host)

	return LabelNode(adapter, nodeName, labels)
}

// TaintNode adds taints to a node
func (s *Service) TaintNode(conn scope.SSHConnection, host string, nodeName string, taints []string) error {
	// Type assert to get concrete implementation
	connImpl, ok := conn.(*scope.SSHConnectionImpl)
	if !ok {
		return fmt.Errorf("connection is not *scope.SSHConnectionImpl")
	}

	adapter := NewConnection(connImpl, host)

	return TaintNode(adapter, nodeName, taints)
}

// Helper functions

// getTotalNodeCount returns the total number of nodes in the cluster
func (s *Service) getTotalNodeCount() int {
	total := 0

	// Count unique hosts across all roles
	hostMap := make(map[string]bool)

	for _, name := range s.cluster.RoleGroups.Master {
		hostMap[name] = true
	}
	for _, name := range s.cluster.RoleGroups.Worker {
		hostMap[name] = true
	}
	for _, name := range s.cluster.RoleGroups.Etcd {
		hostMap[name] = true
	}

	total = len(hostMap)
	if total == 0 {
		total = len(s.cluster.Hosts)
	}

	return total
}

// InstallCluster is a high-level method to install the entire cluster
func (s *Service) InstallCluster(sshManager scope.SSHManager) error {
	logger.Log.Info("=== Starting RKE2 Cluster Installation ===")

	// 1. Prepare local files
	if err := s.PrepareLocal(); err != nil {
		return err
	}

	// 2. Install first master
	firstMaster := s.cluster.GetFirstMaster()
	if firstMaster == nil {
		return fmt.Errorf("no master node found")
	}

	logger.Log.Infof("Installing on first master: %s", firstMaster.Name)
	firstMasterConn, err := sshManager.Connect(firstMaster)
	if err != nil {
		return fmt.Errorf("failed to connect to first master: %w", err)
	}

	if err := s.InstallFirstServer(firstMasterConn, firstMaster); err != nil {
		return err
	}

	// 3. Get token
	token, err := s.GetToken(firstMasterConn, firstMaster.Name)
	if err != nil {
		return fmt.Errorf("failed to get token: %w", err)
	}

	s.installer.token = token
	logger.Log.Debugf("Got join token: %s", token[:16]+"...")

	// 4. Install additional masters
	masters := s.cluster.GetMasterHosts()
	// Use internalAddress for server URL if available
	serverAddr := firstMaster.Address
	if firstMaster.InternalAddress != "" {
		serverAddr = firstMaster.InternalAddress
	}
	serverURL := fmt.Sprintf("https://%s:9345", serverAddr)

	for _, master := range masters {
		if master.Name == firstMaster.Name {
			continue // Skip first master
		}

		logger.Log.Infof("Installing on master: %s", master.Name)
		conn, err := sshManager.Connect(master)
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", master.Name, err)
		}

		if err := s.InstallAdditionalServer(conn, master, serverURL); err != nil {
			return err
		}
	}

	// 5. Install workers (exclude nodes that are already servers)
	workers := s.cluster.GetWorkerHosts()
	masterMap := make(map[string]bool)

	// Build map of all master nodes
	for _, master := range masters {
		masterMap[master.Name] = true
	}

	for _, worker := range workers {
		// Skip if this node is already a server node
		if masterMap[worker.Name] {
			logger.Log.Infof("Skipping worker installation on %s (already installed as server)", worker.Name)
			continue
		}

		logger.Log.Infof("Installing on worker: %s", worker.Name)
		conn, err := sshManager.Connect(worker)
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", worker.Name, err)
		}

		if err := s.InstallAgent(conn, worker, serverURL); err != nil {
			return err
		}
	}

	// 6. Wait for cluster to be ready
	if err := s.WaitForReady(firstMasterConn, firstMaster.Name); err != nil {
		return err
	}

	// 7. Health check
	if err := s.CheckHealth(firstMasterConn, firstMaster.Name); err != nil {
		logger.Log.Warnf("Health check failed: %v", err)
		// Not fatal
	}

	logger.Log.Info("=== RKE2 Cluster Installation Completed ===")
	return nil
}
