package service

import (
	"fmt"
	"strings"
	"time"

	"github.com/rainbond/rainbond-offline-installer/internal/mysql"
	"github.com/rainbond/rainbond-offline-installer/internal/rainbond"
	"github.com/rainbond/rainbond-offline-installer/internal/registry"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// ComponentServiceImpl implements ComponentService
type ComponentServiceImpl struct {
	clusterScope *scope.ClusterScope
}

// Name returns the service name
func (s *ComponentServiceImpl) Name() string {
	return "ComponentService"
}

// PreCheck performs pre-installation checks
func (s *ComponentServiceImpl) PreCheck() error {
	// Check if Kubernetes is running on first master
	firstMaster := s.clusterScope.Cluster.GetFirstMaster()
	if firstMaster == nil {
		return fmt.Errorf("no master node found")
	}

	conn, err := s.clusterScope.SSHManager.Connect(firstMaster)
	if err != nil {
		return fmt.Errorf("failed to connect to master: %w", err)
	}

	// Check if kubectl is available
	_, _, err = conn.RunCommand("kubectl version --client")
	if err != nil {
		return fmt.Errorf("kubectl is not available")
	}

	return nil
}

// Install performs the installation
func (s *ComponentServiceImpl) Install() error {
	cluster := s.clusterScope.Cluster

	// Install Helm
	if err := s.InstallHelm(); err != nil {
		return fmt.Errorf("failed to install Helm: %w", err)
	}

	// Install Harbor if enabled (using standalone Docker Compose deployment)
	if cluster.Registry.Harbor.Enabled {
		if err := s.InstallHarborStandalone(); err != nil {
			return fmt.Errorf("failed to install Harbor: %w", err)
		}
	}

	// Install MySQL if enabled
	if cluster.Database.MySQL.Enabled {
		if err := s.InstallMySQL(); err != nil {
			return fmt.Errorf("failed to install MySQL: %w", err)
		}
	}

	return nil
}

// PostCheck performs post-installation verification
func (s *ComponentServiceImpl) PostCheck() error {
	// Verify Helm is installed
	firstMaster := s.clusterScope.Cluster.GetFirstMaster()
	conn, err := s.clusterScope.SSHManager.Connect(firstMaster)
	if err != nil {
		return err
	}

	_, _, err = conn.RunCommand("helm version")
	if err != nil {
		return fmt.Errorf("helm is not installed correctly")
	}

	return nil
}

// InstallHelm installs Helm
func (s *ComponentServiceImpl) InstallHelm() error {
	logger.Log.Info(renderComponentHeader("InstallHelm", "Install Helm"))

	firstMaster := s.clusterScope.Cluster.GetFirstMaster()
	if firstMaster == nil {
		return fmt.Errorf("no master node found")
	}

	conn, err := s.clusterScope.SSHManager.Connect(firstMaster)
	if err != nil {
		return fmt.Errorf("failed to connect to master: %w", err)
	}

	// Check if Helm is already installed
	stdout, _, err := conn.RunCommand("helm version 2>/dev/null")
	if err == nil && strings.Contains(stdout, "version") {
		logger.Log.Info(renderComponentMessage("InstallHelm", "Helm already installed"))
		return nil
	}

	// Install Helm using official script
	script := `
#!/bin/bash
set -e

# Download Helm installation script
curl -fsSL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-3 -o /tmp/get_helm.sh

# Install Helm
chmod 700 /tmp/get_helm.sh
/tmp/get_helm.sh

# Cleanup
rm -f /tmp/get_helm.sh

# Verify installation
helm version
`

	stdout, stderr, err := conn.RunScript(script)
	if err != nil {
		return fmt.Errorf("failed to install Helm (stderr: %s): %w", stderr, err)
	}

	logger.Log.Info(renderComponentSuccess("InstallHelm", fmt.Sprintf("Helm installed: %s", strings.Split(stdout, "\n")[0])))
	return nil
}

// InstallHarborStandalone installs Harbor on dedicated nodes using Docker Compose
// Following KubeKey's approach for standalone registry deployment
func (s *ComponentServiceImpl) InstallHarborStandalone() error {
	fmt.Println("  - Installing Harbor on dedicated registry nodes...")

	// Create registry service
	registryService, err := registry.NewService(s.clusterScope.Cluster, s.clusterScope.SSHManager)
	if err != nil {
		return fmt.Errorf("failed to create registry service: %w", err)
	}

	// Pre-check
	if err := registryService.PreCheck(); err != nil {
		return fmt.Errorf("Harbor pre-check failed: %w", err)
	}

	// Install Harbor
	if err := registryService.InstallHarbor(); err != nil {
		return fmt.Errorf("Harbor installation failed: %w", err)
	}

	// Post-check
	if err := registryService.PostCheck(); err != nil {
		return fmt.Errorf("Harbor post-check failed: %w", err)
	}

	fmt.Println("    ✓ Harbor installed successfully on dedicated nodes")
	return nil
}

// InstallHarbor installs Harbor via Helm (DEPRECATED - kept for backward compatibility)
// This method is deprecated. Use InstallHarborStandalone instead.
func (s *ComponentServiceImpl) InstallHarbor() error {
	fmt.Println("  - Installing Harbor via Helm...")

	cluster := s.clusterScope.Cluster
	harborConfig := cluster.Registry.Harbor

	firstMaster := s.clusterScope.Cluster.GetFirstMaster()
	conn, err := s.clusterScope.SSHManager.Connect(firstMaster)
	if err != nil {
		return fmt.Errorf("failed to connect to master: %w", err)
	}

	// Step 1: Add Harbor Helm repository
	fmt.Println("    - Adding Harbor Helm repository...")
	_, stderr, err := conn.RunCommand("helm repo add harbor https://helm.goharbor.io")
	if err != nil && !strings.Contains(stderr, "already exists") {
		return fmt.Errorf("failed to add Harbor repo (stderr: %s): %w", stderr, err)
	}

	// Update Helm repositories
	_, stderr, err = conn.RunCommand("helm repo update")
	if err != nil {
		return fmt.Errorf("failed to update Helm repos (stderr: %s): %w", stderr, err)
	}

	fmt.Println("      ✓ Harbor repository added")

	// Step 2: Create namespace
	namespace := "harbor-system"
	fmt.Printf("    - Creating namespace %s...\n", namespace)
	conn.RunCommand(fmt.Sprintf("kubectl create namespace %s 2>/dev/null || true", namespace))

	// Step 3: Prepare values file
	fmt.Println("    - Preparing Harbor values...")
	valuesYAML, err := s.generateHarborValues(harborConfig)
	if err != nil {
		return fmt.Errorf("failed to generate Harbor values: %w", err)
	}

	// Write values to remote file
	valuesPath := "/tmp/harbor-values.yaml"
	if err := conn.(*scope.SSHConnectionImpl).WriteFile(valuesPath, valuesYAML, 0644); err != nil {
		return fmt.Errorf("failed to write Harbor values: %w", err)
	}

	// Step 4: Install Harbor using Helm
	fmt.Println("    - Installing Harbor chart (this may take 5-10 minutes)...")
	chartVersion := harborConfig.HelmChart.Version
	if chartVersion == "" {
		chartVersion = "1.14.0"
	}

	installCmd := fmt.Sprintf(
		"helm upgrade --install harbor harbor/harbor "+
			"--namespace %s "+
			"--version %s "+
			"--values %s "+
			"--wait "+
			"--timeout 20m",
		namespace,
		chartVersion,
		valuesPath,
	)

	_, stderr, err = conn.RunCommand(installCmd)
	if err != nil {
		return fmt.Errorf("failed to install Harbor (stderr: %s): %w", stderr, err)
	}

	fmt.Println("      ✓ Harbor installed successfully")

	// Step 5: Wait for all pods to be ready
	fmt.Println("    - Waiting for Harbor pods to be ready...")
	if err := s.waitForHarborReady(conn, namespace); err != nil {
		return fmt.Errorf("Harbor pods not ready: %w", err)
	}

	fmt.Println("      ✓ All Harbor pods are ready")

	// Step 6: Display access information
	externalURL := cluster.GetHarborExternalURL()
	adminPassword := cluster.GetHarborAdminPassword()

	fmt.Println("\n    📦 Harbor Installation Complete!")
	fmt.Printf("       URL: %s\n", externalURL)
	fmt.Printf("       Username: admin\n")
	fmt.Printf("       Password: %s\n\n", adminPassword)

	// Cleanup
	conn.RunCommand(fmt.Sprintf("rm -f %s", valuesPath))

	return nil
}

// generateHarborValues generates Harbor Helm values YAML
func (s *ComponentServiceImpl) generateHarborValues(harborConfig v1alpha1.HarborConfig) (string, error) {
	cluster := s.clusterScope.Cluster

	// Get values from configuration or use defaults from HelmChart.Values
	values := harborConfig.HelmChart.Values
	if values == nil {
		values = make(map[string]interface{})
	}

	// Build values YAML
	var builder strings.Builder

	// Expose configuration
	exposeType := "nodePort"
	if expose, ok := values["expose"].(map[string]interface{}); ok {
		if t, ok := expose["type"].(string); ok {
			exposeType = t
		}
	}

	builder.WriteString(fmt.Sprintf(`expose:
  type: %s
  tls:
    enabled: true
    certSource: auto
`, exposeType))

	if exposeType == "nodePort" {
		httpPort := 30002
		httpsPort := 30003
		if expose, ok := values["expose"].(map[string]interface{}); ok {
			if np, ok := expose["nodePort"].(map[string]interface{}); ok {
				if ports, ok := np["ports"].(map[string]interface{}); ok {
					if p, ok := ports["http"].(int); ok {
						httpPort = p
					}
					if p, ok := ports["https"].(int); ok {
						httpsPort = p
					}
				}
			}
		}

		builder.WriteString(fmt.Sprintf(`  nodePort:
    ports:
      http: %d
      https: %d
`, httpPort, httpsPort))
	}

	// External URL
	externalURL := cluster.GetHarborExternalURL()
	if externalURL == "" {
		// Use first registry node IP with default port
		registryHosts := cluster.GetRegistryHosts()
		if len(registryHosts) > 0 {
			externalURL = fmt.Sprintf("https://%s:30003", registryHosts[0].Address)
		}
	}
	builder.WriteString(fmt.Sprintf("\nexternalURL: %s\n", externalURL))

	// Admin password
	adminPassword := cluster.GetHarborAdminPassword()
	builder.WriteString(fmt.Sprintf("\nharborAdminPassword: \"%s\"\n", adminPassword))

	// Persistence configuration
	if cluster.Storage.NFS.Enabled {
		storageClass := "nfs-storage" // Fixed NFS StorageClass name

		builder.WriteString(fmt.Sprintf(`
persistence:
  enabled: true
  persistentVolumeClaim:
    registry:
      storageClass: %s
      size: 200Gi
    database:
      storageClass: %s
      size: 10Gi
    redis:
      storageClass: %s
      size: 10Gi
    trivy:
      storageClass: %s
      size: 20Gi
`, storageClass, storageClass, storageClass, storageClass))
	}

	// Trivy (vulnerability scanner)
	builder.WriteString(`
trivy:
  enabled: true
`)

	return builder.String(), nil
}

// waitForHarborReady waits for all Harbor pods to be ready
func (s *ComponentServiceImpl) waitForHarborReady(conn scope.SSHConnection, namespace string) error {
	maxRetries := 60 // 10 minutes (60 * 10s)
	for i := 0; i < maxRetries; i++ {
		stdout, _, err := conn.RunCommand(fmt.Sprintf(
			"kubectl get pods -n %s -o jsonpath='{.items[*].status.conditions[?(@.type==\"Ready\")].status}'",
			namespace,
		))

		if err == nil {
			// Check if all pods are ready
			statuses := strings.Fields(stdout)
			allReady := true
			for _, status := range statuses {
				if status != "True" {
					allReady = false
					break
				}
			}

			if allReady && len(statuses) > 0 {
				return nil
			}
		}

		// Wait before retry
		time.Sleep(10 * time.Second)
		if i%6 == 0 { // Print progress every minute
			fmt.Printf("      ... still waiting (%d/%d)\n", i/6, maxRetries/6)
		}
	}

	return fmt.Errorf("timeout waiting for Harbor pods to be ready")
}

// InstallMySQL installs MySQL cluster
func (s *ComponentServiceImpl) InstallMySQL() error {
	logger.Log.Info(renderComponentHeader("InstallMySQL", "Install MySQL cluster"))

	cluster := s.clusterScope.Cluster
	if !cluster.Database.MySQL.Enabled {
		logger.Log.Info(renderComponentMessage("InstallMySQL", "MySQL is disabled, skipping"))
		return nil
	}

	// Create MySQL service using new modular implementation
	mysqlService, err := mysql.NewService(cluster)
	if err != nil {
		return fmt.Errorf("failed to create MySQL service: %w", err)
	}

	// Install MySQL cluster
	if err := mysqlService.Install(); err != nil {
		return fmt.Errorf("MySQL installation failed: %w", err)
	}

	logger.Log.Info(renderComponentSuccess("InstallMySQL", "MySQL cluster installed successfully"))
	return nil
}

// InstallRainbond installs Rainbond platform
func (s *ComponentServiceImpl) InstallRainbond() error {
	logger.Log.Info(renderComponentHeader("InstallRainbond", "Install Rainbond platform"))

	cluster := s.clusterScope.Cluster
	if cluster.Rainbond.Version == "" {
		logger.Log.Info(renderComponentMessage("InstallRainbond", "Rainbond is not configured, skipping"))
		return nil
	}

	// Create Rainbond service using new modular implementation
	rainbondService, err := rainbond.NewService(cluster, s.clusterScope.SSHManager)
	if err != nil {
		return fmt.Errorf("failed to create Rainbond service: %w", err)
	}

	// Install Rainbond
	if err := rainbondService.Install(); err != nil {
		return fmt.Errorf("Rainbond installation failed: %w", err)
	}

	logger.Log.Info(renderComponentSuccess("InstallRainbond", "Rainbond platform installed successfully"))
	return nil
}
