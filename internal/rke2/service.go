package rke2

import (
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
)

// Service provides RKE2 installation service using the new implementation
type Service struct {
	cluster            *v1alpha1.Cluster
	installer          *Installer
	packageMode        string
	multiArch          bool
	onlineBootstrapDir string
	downloadPackage    func(*packages.Package, string) error
	installServer      func(Connection, bool, string, string, string) error
	copyKubeconfig     func(Connection) error
}

// NewService creates a new RKE2 service
func NewService(cluster *v1alpha1.Cluster, packageMode string, multiArch ...bool) *Service {
	rke2Version := cluster.Kubernetes.Version
	if rke2Version == "" {
		rke2Version = version.DefaultRKE2Version
	}

	// Determine mirror URL based on configuration (used only for checksum file fallback)
	mirrorBaseURL := getMirrorURL(cluster.Kubernetes.Mirror)

	installer := NewInstallerWithMirror(rke2Version, RKE2DefaultToken, mirrorBaseURL)
	installer.calicoVersion = cluster.Kubernetes.ResolvedCalicoVersion
	installer.SetPackageMode(packageMode)
	multiArchEnabled := len(multiArch) > 0 && multiArch[0]
	installer.SetMultiArch(multiArchEnabled)
	installer.SetRainbondVersion(cluster.Rainbond.Version)
	installer.SetRegistryConfig(NewRegistryConfigForCluster(cluster))
	installer.SetAllowDeferredSystemAddons(clusterHasDedicatedWorkerHosts(cluster))
	if cni := strings.TrimSpace(cluster.Kubernetes.CNI); cni != "" {
		installer.serverConfig.CNI = cni
	}
	if registrationAddress := strings.TrimSpace(cluster.Kubernetes.RegistrationAddress); registrationAddress != "" {
		installer.serverConfig.TLSSans = []string{registrationAddress}
	}

	return &Service{
		cluster:            cluster,
		installer:          installer,
		packageMode:        normalizePackageMode(packageMode),
		multiArch:          multiArchEnabled,
		onlineBootstrapDir: installer.onlineBootstrapDir,
		downloadPackage:    downloadBootstrapPackage,
		installServer:      installer.InstallServer,
		copyKubeconfig:     installer.CopyKubeconfig,
	}
}

func clusterHasDedicatedWorkerHosts(cluster *v1alpha1.Cluster) bool {
	if cluster == nil {
		return false
	}

	for _, worker := range cluster.GetWorkerHosts() {
		if worker == nil {
			continue
		}
		if cluster.HasRole(worker.Name, "master") || cluster.HasRole(worker.Name, "etcd") {
			continue
		}
		return true
	}

	return false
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
	if s.packageMode == "online" {
		s.installer.SetOnlineBootstrapDir(s.onlineBootstrapDir)
		return s.prepareOnlineBootstrapImages()
	}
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

	return s.installFirstServerWithConnection(adapter, hostConfig)
}

func (s *Service) installFirstServerWithConnection(conn Connection, hostConfig *v1alpha1.HostConfig) error {
	// Configure server based on node role
	s.configureServerRole(hostConfig.Name)

	// Install
	if err := s.installServer(conn, true, hostConfig.Name, hostConfig.InternalAddress, hostConfig.Address); err != nil {
		return fmt.Errorf("failed to install first server: %w", err)
	}

	// Copy kubeconfig (only for nodes with control-plane)
	if !s.cluster.IsEtcdOnlyNode(hostConfig.Name) {
		if err := s.copyKubeconfig(conn); err != nil {
			logger.Log.Warnf("Failed to copy kubeconfig: %v", err)
			// Not fatal
		}
		if err := s.installKubectl(conn); err != nil {
			return fmt.Errorf("failed to install kubectl on first server: %w", err)
		}
	}

	logger.Log.Info("First server installed successfully")
	return nil
}

func (s *Service) installKubectl(conn Connection) error {
	logger.Log.Debugf("[%s] Installing kubectl to %s...", conn.GetHost(), SystemKubectlBinary)

	commands := []string{
		"mkdir -p /usr/local/bin",
		fmt.Sprintf("cp %s %s", RKE2KubectlBinary, SystemKubectlBinary),
		fmt.Sprintf("chmod 755 %s", SystemKubectlBinary),
	}

	for _, cmd := range commands {
		if _, _, err := conn.RunCommand(cmd); err != nil {
			return fmt.Errorf("failed to execute '%s': %w", cmd, err)
		}
	}

	return nil
}

func normalizePackageMode(mode string) string {
	mode = strings.TrimSpace(strings.ToLower(mode))
	if mode == "" {
		return "offline"
	}
	return mode
}

func downloadBootstrapPackage(pkg *packages.Package, outputDir string) error {
	downloader := packages.NewDownloader(outputDir)
	return downloader.DownloadPackage(pkg)
}

func (s *Service) prepareOnlineBootstrapImages() error {
	firstServer := s.cluster.GetFirstServer()
	if firstServer == nil {
		return fmt.Errorf("no server node found for online bootstrap preparation")
	}

	if !isLocalClusterHost(firstServer) {
		return fmt.Errorf("online mode requires roi to run on the first server (%s)", firstServer.Name)
	}

	arch := detectLocalArch()
	imagePkgs, err := selectOnlineBootstrapImagePackages(s.installer.version, s.cluster.Rainbond.Version, arch, s.cluster.Kubernetes.CNI, s.multiArch)
	if err != nil {
		return err
	}

	logger.Log.Infof("Preparing online RKE2 bootstrap images on first server: %s", firstServer.Name)
	logger.Log.Infof("  - Target directory: %s", s.onlineBootstrapDir)

	if err := os.MkdirAll(s.onlineBootstrapDir, 0755); err != nil {
		return fmt.Errorf("failed to create online bootstrap directory %s: %w", s.onlineBootstrapDir, err)
	}

	for _, imagePkg := range imagePkgs {
		logger.Log.Infof("  - Bootstrap image: %s", imagePkg.Name)
		if err := s.downloadPackage(imagePkg, s.onlineBootstrapDir); err != nil {
			return fmt.Errorf("failed to prepare online bootstrap image %s: %w", imagePkg.Name, err)
		}
	}

	return nil
}

func selectOnlineBootstrapImagePackages(rke2Version, rainbondVersion, arch, cni string, multiArch ...bool) ([]*packages.Package, error) {
	var selected []*packages.Package
	requestedArch := arch
	rke2ImageNames := []string{fmt.Sprintf("rke2-images.linux-%s.tar.zst", arch)}
	rainbondImageName := fmt.Sprintf("rainbond-images-%s.tar.zst", arch)
	if len(multiArch) > 0 && multiArch[0] {
		requestedArch = "all"
		rke2ImageNames = []string{
			"rke2-images-multiarch.tar.zst",
		}
		rainbondImageName = "rainbond-images-multiarch.tar.zst"
	}
	if packages.CNIRequiresCalicoImages(cni) {
		rke2ImageNames = append(rke2ImageNames, packages.CalicoImagePackageName(requestedArch))
	}
	if requestedArch == "all" {
		rke2ImageNames = append(rke2ImageNames, bootstrapRuntimeArchive(arch))
	}

	rke2Packages := packages.GetRKE2Packages(rke2Version, requestedArch)
	for _, imageName := range rke2ImageNames {
		found := false
		for _, pkg := range rke2Packages {
			if pkg.Name == imageName {
				copy := pkg
				selected = append(selected, &copy)
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("rke2 bootstrap image package %s not found for version %s arch %s", imageName, rke2Version, arch)
		}
	}

	for _, pkg := range packages.GetRainbondPackages(rainbondVersion, requestedArch) {
		if pkg.Name == rainbondImageName {
			copy := pkg
			selected = append(selected, &copy)
			return selected, nil
		}
	}

	return nil, fmt.Errorf("rainbond bootstrap image package not found for version %s arch %s", rainbondVersion, arch)
}

func isLocalClusterHost(host *v1alpha1.HostConfig) bool {
	if host == nil {
		return false
	}

	for _, candidate := range []string{host.Name, host.Address, host.InternalAddress} {
		if isLocalHostAddress(candidate) {
			return true
		}
	}

	return false
}

func isLocalHostAddress(address string) bool {
	if address == "" {
		return false
	}
	if address == "127.0.0.1" || address == "localhost" || address == "::1" {
		return true
	}

	currentHostname, err := os.Hostname()
	if err == nil && address == currentHostname {
		return true
	}

	targetIP := net.ParseIP(address)
	if targetIP == nil {
		return false
	}

	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP == nil {
			continue
		}
		if ipNet.IP.Equal(targetIP) {
			return true
		}
	}

	return false
}

func (s *Service) joinServerURL(server *v1alpha1.HostConfig) string {
	address := strings.TrimSpace(s.cluster.Kubernetes.RegistrationAddress)
	if address == "" {
		address = joinServerAddress(server)
	}
	return "https://" + net.JoinHostPort(address, "9345")
}

func joinServerAddress(server *v1alpha1.HostConfig) string {
	if server == nil {
		return ""
	}
	if addr := strings.TrimSpace(server.InternalAddress); addr != "" {
		return addr
	}
	return strings.TrimSpace(server.Address)
}

// InstallAdditionalServer installs RKE2 on additional server nodes
func (s *Service) InstallAdditionalServer(conn scope.SSHConnection, hostConfig *v1alpha1.HostConfig, serverURL string) error {
	logger.Log.Info("Installing RKE2 on additional server...")

	// Type assert to get concrete implementation
	connImpl, ok := conn.(*scope.SSHConnectionImpl)
	if !ok {
		return fmt.Errorf("connection is not *scope.SSHConnectionImpl")
	}

	// Configure server based on node role
	s.configureServerRole(hostConfig.Name)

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

// configureServerRole configures server based on node role (etcd-only, control-plane-only, or full-server)
func (s *Service) configureServerRole(hostName string) {
	// Reset all disable flags and taints first
	s.installer.serverConfig.DisableAPIServer = false
	s.installer.serverConfig.DisableControllerManager = false
	s.installer.serverConfig.DisableScheduler = false
	s.installer.serverConfig.DisableEtcd = false
	s.installer.serverConfig.NodeTaints = nil

	// Check if node is also a worker - if so, don't add taints
	isWorker := s.cluster.HasRole(hostName, "worker")

	if s.cluster.IsEtcdOnlyNode(hostName) {
		// etcd-only node: disable all control-plane components
		s.installer.serverConfig.DisableAPIServer = true
		s.installer.serverConfig.DisableControllerManager = true
		s.installer.serverConfig.DisableScheduler = true
		// Only add taints if not also a worker
		if !isWorker {
			s.installer.serverConfig.NodeTaints = []string{
				"CriticalAddonsOnly=true:NoExecute",
				"node-role.kubernetes.io/etcd:NoSchedule",
			}
		}
		logger.Log.Debugf("[%s] Configured as etcd-only node (worker: %v)", hostName, isWorker)

	} else if s.cluster.IsControlPlaneOnlyNode(hostName) {
		// control-plane-only node: disable etcd
		s.installer.serverConfig.DisableEtcd = true
		// Only add taints if not also a worker
		if !isWorker {
			s.installer.serverConfig.NodeTaints = []string{
				"CriticalAddonsOnly=true:NoExecute",
				"node-role.kubernetes.io/control-plane:NoSchedule",
			}
		}
		logger.Log.Debugf("[%s] Configured as control-plane-only node (worker: %v)", hostName, isWorker)

	} else if s.cluster.IsFullServerNode(hostName) {
		// full-server node: no components disabled
		// Add taints only if not also a worker
		if !isWorker {
			s.installer.serverConfig.NodeTaints = []string{
				"CriticalAddonsOnly=true:NoExecute",
			}
		}
		logger.Log.Debugf("[%s] Configured as full-server node (worker: %v)", hostName, isWorker)
	}
}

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
	if err := ResolveCalicoVersion(s.cluster, sshManager, false); err != nil {
		return err
	}
	s.installer.calicoVersion = s.cluster.Kubernetes.ResolvedCalicoVersion

	// 1. Prepare local files
	if err := s.PrepareLocal(); err != nil {
		return err
	}

	// 2. Install first server (prioritize nodes with control-plane for kubeconfig access)
	firstServer := s.cluster.GetFirstServer()
	if firstServer == nil {
		return fmt.Errorf("no server node found")
	}

	logger.Log.Info("Step 1/4  Install first server")
	logger.Log.Infof("Installing on first server: %s", firstServer.Name)
	firstServerConn, err := sshManager.Connect(firstServer)
	if err != nil {
		return fmt.Errorf("failed to connect to first server: %w", err)
	}

	if err := s.InstallFirstServer(firstServerConn, firstServer); err != nil {
		return err
	}

	// 3. Get token
	token, err := s.GetToken(firstServerConn, firstServer.Name)
	if err != nil {
		return fmt.Errorf("failed to get token: %w", err)
	}

	s.installer.token = token
	logger.Log.Debugf("Got join token: %s", token[:16]+"...")

	// 4. Install additional servers (etcd + master nodes, excluding first server)
	allServers := s.cluster.GetAllServerHosts()
	serverURL := s.joinServerURL(firstServer)

	logger.Log.Info("Step 2/4  Install additional servers")
	for _, server := range allServers {
		if server.Name == firstServer.Name {
			continue // Skip first server
		}

		logger.Log.Infof("Installing on server: %s", server.Name)
		conn, err := sshManager.Connect(server)
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", server.Name, err)
		}

		if err := s.InstallAdditionalServer(conn, server, serverURL); err != nil {
			return err
		}

		logger.Log.Infof("Waiting for server %s to join cluster...", server.Name)
		serverConnImpl, ok := conn.(*scope.SSHConnectionImpl)
		if !ok {
			return fmt.Errorf("connection is not *scope.SSHConnectionImpl")
		}
		firstServerConnImpl, ok := firstServerConn.(*scope.SSHConnectionImpl)
		if !ok {
			return fmt.Errorf("connection is not *scope.SSHConnectionImpl")
		}
		if err := WaitForAdditionalServerReady(
			NewConnection(serverConnImpl, server.Name),
			NewConnection(firstServerConnImpl, firstServer.Name),
			server.Name,
			server.Address,
			300,
		); err != nil {
			return fmt.Errorf("failed waiting for additional server %s: %w", server.Name, err)
		}
	}

	// 5. Install workers (exclude nodes that are already servers)
	workers := s.cluster.GetWorkerHosts()
	serverMap := make(map[string]bool)

	// Build map of all server nodes
	for _, server := range allServers {
		serverMap[server.Name] = true
	}

	logger.Log.Info("Step 3/4  Install workers")
	for _, worker := range workers {
		// Skip if this node is already a server node
		if serverMap[worker.Name] {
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
	logger.Log.Info("Step 4/4  Wait cluster ready")
	if err := s.WaitForReady(firstServerConn, firstServer.Name); err != nil {
		firstServerConnImpl, ok := firstServerConn.(*scope.SSHConnectionImpl)
		if ok {
			adapter := NewConnection(firstServerConnImpl, firstServer.Name)
			workerTargets := make([]*v1alpha1.HostConfig, 0, len(workers))
			for _, worker := range workers {
				if serverMap[worker.Name] {
					continue
				}
				workerTargets = append(workerTargets, worker)
			}
			if reports, diagErr := RenderWorkerFailureReports(adapter, workerTargets, func(host *v1alpha1.HostConfig) (Connection, error) {
				nodeConn, err := sshManager.Connect(host)
				if err != nil {
					return nil, err
				}
				nodeConnImpl, ok := nodeConn.(*scope.SSHConnectionImpl)
				if !ok {
					return nil, fmt.Errorf("connection is not *scope.SSHConnectionImpl")
				}
				return NewConnection(nodeConnImpl, host.Name), nil
			}, "Wait cluster ready"); diagErr == nil {
				for _, report := range reports {
					fmt.Println(report)
				}
			} else {
				logger.Log.Warnf("Failed to collect worker diagnostics after cluster wait timeout: %v", diagErr)
			}
		}
		return err
	}

	// 7. Health check
	if err := s.CheckHealth(firstServerConn, firstServer.Name); err != nil {
		logger.Log.Warnf("Health check failed: %v", err)
		// Not fatal
	}

	// 8. Label worker nodes
	logger.Log.Info("Labeling worker nodes...")
	adapter := NewConnection(firstServerConn.(*scope.SSHConnectionImpl), firstServer.Name)
	if err := labelWorkerNodes(adapter, workers); err != nil {
		return err
	}

	logger.Log.Info("=== RKE2 Cluster Installation Completed ===")
	return nil
}

func labelWorkerNodes(conn Connection, workers []*v1alpha1.HostConfig) error {
	for _, worker := range workers {
		labels := map[string]string{
			"node-role.kubernetes.io/worker": "true",
		}
		if err := LabelNode(conn, worker.Name, labels); err != nil {
			logger.Log.Warnf("Failed to label worker node %s: %v", worker.Name, err)
			continue
		}
		logger.Log.Infof("✓ Labeled worker node: %s", worker.Name)
	}

	return nil
}
