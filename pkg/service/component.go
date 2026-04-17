package service

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/mysql"
	"github.com/rainbond/rainbond-offline-installer/internal/rainbond"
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
