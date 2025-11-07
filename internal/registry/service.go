package registry

import (
	"fmt"
	"path/filepath"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// Service handles Harbor registry installation on standalone nodes
// Following KubeKey's approach: Docker Compose deployment on dedicated nodes
type Service struct {
	cluster        *v1alpha1.Cluster
	sshManager     scope.SSHManager
	packageManager *packages.Manager
	workDir        string
}

// NewService creates a new registry service
func NewService(cluster *v1alpha1.Cluster, sshManager scope.SSHManager) (*Service, error) {
	// Create work directory for certificates and temporary files
	workDir := filepath.Join("/tmp", "roi-registry")

	// Initialize package manager for offline packages
	pkgManager, err := packages.NewManager("./offline-packages")
	if err != nil {
		logger.Log.Warnf("Failed to initialize package manager: %v", err)
	}

	return &Service{
		cluster:        cluster,
		sshManager:     sshManager,
		packageManager: pkgManager,
		workDir:        workDir,
	}, nil
}

// InstallHarbor installs Harbor on registry nodes
func (s *Service) InstallHarbor() error {
	if !s.cluster.Registry.Harbor.Enabled {
		logger.Log.Info("Harbor is not enabled, skipping installation")
		return nil
	}

	logger.Log.Info("Installing Harbor on registry nodes...")

	// Get registry nodes
	registryHosts := s.cluster.GetRegistryHosts()
	if len(registryHosts) == 0 {
		return fmt.Errorf("no registry nodes configured")
	}

	// Prepare certificate manager
	registryIPs := make([]string, 0)
	hostnames := make([]string, 0)

	for _, host := range registryHosts {
		registryIPs = append(registryIPs, host.Address)
		if host.InternalAddress != "" && host.InternalAddress != host.Address {
			registryIPs = append(registryIPs, host.InternalAddress)
		}
		hostnames = append(hostnames, host.Address)
	}

	// Determine protocol (default to http for simplicity)
	protocol := "http"
	if s.cluster.Registry.Harbor.Protocol == "https" {
		protocol = "https"
	}

	// Generate certificates only if using HTTPS
	var certManager *CertManager
	if protocol == "https" {
		certManager = NewCertManager(s.workDir, registryIPs, hostnames)
		if err := certManager.GenerateCertificates(); err != nil {
			return fmt.Errorf("failed to generate certificates: %w", err)
		}
	}

	// Install Harbor on each registry node
	for i := range registryHosts {
		logger.Log.Infof("Installing Harbor on node %s (%d/%d)...", registryHosts[i].Name, i+1, len(registryHosts))

		conn, err := s.sshManager.Connect(registryHosts[i])
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", registryHosts[i].Name, err)
		}

		// Get Harbor address
		hostname := registryHosts[i].Address

		// Install Docker and Docker Compose with Harbor address for insecure-registries
		dockerInstaller := NewDockerInstaller(conn, s.packageManager, hostname)
		if err := dockerInstaller.Install(); err != nil {
			return fmt.Errorf("failed to install Docker on %s: %w", registryHosts[i].Name, err)
		}

		// Sync certificates to registry node (only for HTTPS)
		if protocol == "https" {
			if err := certManager.SyncCertsToNode(conn, hostname); err != nil {
				return fmt.Errorf("failed to sync certificates to %s: %w", registryHosts[i].Name, err)
			}
		}

		// Install Harbor
		harborInstaller := NewHarborInstaller(conn, s.packageManager, s.cluster.Registry.Harbor, hostname, s.workDir)
		harborInstaller.SetProtocol(protocol)

		// Set admin password if configured
		if adminPassword := s.getHarborAdminPassword(); adminPassword != "" {
			harborInstaller.SetAdminPassword(adminPassword)
		}

		if err := harborInstaller.Install(); err != nil {
			return fmt.Errorf("failed to install Harbor on %s: %w", registryHosts[i].Name, err)
		}

		// Display access information
		accessInfo := harborInstaller.GetAccessInfo()
		logger.Log.Infof("\n📦 Harbor installed on %s:", registryHosts[i].Name)
		logger.Log.Infof("   URL: %s", accessInfo["url"])
		logger.Log.Infof("   Username: %s", accessInfo["username"])
		logger.Log.Infof("   Password: %s\n", accessInfo["password"])
	}

	// Sync certificates to all cluster nodes (only for HTTPS)
	if protocol == "https" {
		if err := s.syncCertsToAllNodes(certManager); err != nil {
			return fmt.Errorf("failed to sync certificates to cluster nodes: %w", err)
		}
	} else {
		// For HTTP mode, configure RKE2 insecure registry
		logger.Log.Info("Configuring RKE2 insecure registry for HTTP mode...")
		if err := s.configureInsecureRegistry(); err != nil {
			return fmt.Errorf("failed to configure insecure registry: %w", err)
		}
	}

	logger.Log.Info("✓ Harbor installation completed successfully")
	return nil
}

// syncCertsToAllNodes syncs Harbor certificates to all cluster nodes
func (s *Service) syncCertsToAllNodes(certManager *CertManager) error {
	logger.Log.Info("Syncing Harbor certificates to all cluster nodes...")

	// Get registry domain (first registry node address)
	registryHosts := s.cluster.GetRegistryHosts()
	if len(registryHosts) == 0 {
		return fmt.Errorf("no registry nodes found")
	}
	registryDomain := registryHosts[0].Address

	// Sync to all hosts
	allHosts := s.cluster.Hosts
	for i := range allHosts {
		// Skip registry nodes (already have certificates)
		if s.isRegistryNode(allHosts[i].Name) {
			continue
		}

		logger.Log.Infof("Syncing certificates to %s (%d/%d)...", allHosts[i].Name, i+1, len(allHosts))

		conn, err := s.sshManager.Connect(&allHosts[i])
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", allHosts[i].Name, err)
		}

		if err := certManager.SyncCertsToAllNodes(conn, allHosts[i].Name, registryDomain); err != nil {
			return fmt.Errorf("failed to sync certificates to %s: %w", allHosts[i].Name, err)
		}
	}

	logger.Log.Info("✓ Certificates synced to all nodes")
	return nil
}

// PreCheck performs pre-installation checks for Harbor
func (s *Service) PreCheck() error {
	if !s.cluster.Registry.Harbor.Enabled {
		return nil
	}

	logger.Log.Info("Performing Harbor pre-installation checks...")

	// Get registry nodes
	registryHosts := s.cluster.GetRegistryHosts()
	if len(registryHosts) == 0 {
		return fmt.Errorf("no registry nodes configured")
	}

	// Check each registry node
	for i := range registryHosts {
		conn, err := s.sshManager.Connect(registryHosts[i])
		if err != nil {
			return fmt.Errorf("failed to connect to registry node %s: %w", registryHosts[i].Name, err)
		}

		// Check disk space for Harbor data
		stdout, _, err := conn.RunCommand(fmt.Sprintf("df -BG %s | tail -1 | awk '{print $4}' | sed 's/G//'", HarborDataPath))
		if err == nil {
			logger.Log.Debugf("Available disk space on %s: %sG", registryHosts[i].Name, stdout)
		}

		// Check if ports 80 and 443 are available
		_, _, err = conn.RunCommand("! ss -tlnp | grep -E ':(80|443)\\s'")
		if err != nil {
			logger.Log.Warnf("Ports 80 or 443 may be in use on %s", registryHosts[i].Name)
		}
	}

	logger.Log.Info("✓ Harbor pre-checks passed")
	return nil
}

// PostCheck performs post-installation verification for Harbor
func (s *Service) PostCheck() error {
	if !s.cluster.Registry.Harbor.Enabled {
		return nil
	}

	logger.Log.Info("Verifying Harbor installation...")

	registryHosts := s.cluster.GetRegistryHosts()
	for i := range registryHosts {
		conn, err := s.sshManager.Connect(registryHosts[i])
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", registryHosts[i].Name, err)
		}

		// Check if Harbor service is running
		_, stderr, err := conn.RunCommand("systemctl is-active harbor")
		if err != nil {
			return fmt.Errorf("Harbor service is not running on %s (stderr: %s): %w", registryHosts[i].Name, stderr, err)
		}

		// Check if Harbor containers are up
		harborInstaller := NewHarborInstaller(conn, s.packageManager, s.cluster.Registry.Harbor, registryHosts[i].Address, s.workDir)
		if err := harborInstaller.CheckHarbor(); err != nil {
			return fmt.Errorf("Harbor containers check failed on %s: %w", registryHosts[i].Name, err)
		}

		logger.Log.Infof("✓ Harbor is running on %s", registryHosts[i].Name)
	}

	logger.Log.Info("✓ Harbor post-checks passed")
	return nil
}

// isRegistryNode checks if a node is a registry node
func (s *Service) isRegistryNode(nodeName string) bool {
	for _, registryNode := range s.cluster.RoleGroups.Registry {
		if registryNode == nodeName {
			return true
		}
	}
	return false
}

// getHarborAdminPassword gets Harbor admin password from configuration
func (s *Service) getHarborAdminPassword() string {
	// Try new config format first
	if s.cluster.Registry.Harbor.AdminPassword != "" {
		return s.cluster.Registry.Harbor.AdminPassword
	}

	// Fallback to old Helm values format for backward compatibility
	if values := s.cluster.Registry.Harbor.HelmChart.Values; values != nil {
		if password, ok := values["harborAdminPassword"].(string); ok && password != "" {
			return password
		}
	}

	// Use default
	return "Harbor12345"
}

// configureInsecureRegistry configures RKE2 to allow insecure registry access (HTTP mode)
func (s *Service) configureInsecureRegistry() error {
	registryHosts := s.cluster.GetRegistryHosts()
	if len(registryHosts) == 0 {
		return fmt.Errorf("no registry nodes found")
	}
	registryAddress := registryHosts[0].Address

	logger.Log.Info("Configuring RKE2 insecure registry on all cluster nodes...")

	// Get all cluster nodes (master + worker)
	allHosts := s.cluster.Hosts
	for i := range allHosts {
		// Skip registry nodes
		if s.isRegistryNode(allHosts[i].Name) {
			continue
		}

		logger.Log.Infof("Configuring insecure registry on %s...", allHosts[i].Name)

		conn, err := s.sshManager.Connect(&allHosts[i])
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", allHosts[i].Name, err)
		}

		// Create RKE2 registries.yaml
		registriesConfig := fmt.Sprintf(`mirrors:
  "%s":
    endpoint:
      - "http://%s"
`, registryAddress, registryAddress)

		// Write to RKE2 config directory
		rke2ConfigDir := "/etc/rancher/rke2"
		if _, _, err := conn.RunCommand(fmt.Sprintf("mkdir -p %s", rke2ConfigDir)); err != nil {
			return fmt.Errorf("failed to create RKE2 config directory: %w", err)
		}

		registriesPath := filepath.Join(rke2ConfigDir, "registries.yaml")
		if err := conn.(*scope.SSHConnectionImpl).WriteFile(registriesPath, registriesConfig, 0644); err != nil {
			return fmt.Errorf("failed to write registries.yaml: %w", err)
		}

		logger.Log.Infof("✓ Insecure registry configured on %s", allHosts[i].Name)
	}

	logger.Log.Info("✓ RKE2 insecure registry configuration completed")
	return nil
}
