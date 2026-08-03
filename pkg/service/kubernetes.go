package service

import (
	"fmt"
	"strings"
	"time"

	"github.com/rainbond/rainbond-offline-installer/internal/rke2"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// KubernetesServiceImpl implements KubernetesService
type KubernetesServiceImpl struct {
	machineScope *scope.MachineScope
}

// Name returns the service name
func (s *KubernetesServiceImpl) Name() string {
	return "KubernetesService"
}

// PreCheck performs pre-installation checks
func (s *KubernetesServiceImpl) PreCheck() error {
	// Check if required tools are available
	conn := s.machineScope.Connection

	// Check systemd
	_, _, err := conn.RunCommand("systemctl --version")
	if err != nil {
		return fmt.Errorf("systemd is required but not available")
	}

	return nil
}

// Install performs the installation
func (s *KubernetesServiceImpl) Install() error {
	// This should be called at cluster level, not machine level
	// For now, we'll check if this is the first master and delegate to it
	if s.machineScope.IsMaster() {
		return s.InstallClusterWide()
	}

	// For non-master nodes, installation should be coordinated from the cluster level
	// This method shouldn't be called directly for worker nodes
	return fmt.Errorf("Install() should be called from cluster scope, not machine scope for non-master nodes")
}

// InstallRKE2 installs RKE2 - delegates to cluster-wide installation
func (s *KubernetesServiceImpl) InstallRKE2() error {
	return s.InstallClusterWide()
}

// InstallClusterWide installs RKE2 cluster-wide (should be called from first master)
func (s *KubernetesServiceImpl) InstallClusterWide() error {
	cluster := s.machineScope.ClusterScope.Cluster
	sshManager := s.machineScope.ClusterScope.SSHManager

	// Create new RKE2 service
	rke2Service := rke2.NewService(cluster, s.machineScope.ClusterScope.Options.PackageMode, s.machineScope.ClusterScope.Options.MultiArch)

	// Run cluster installation
	if err := rke2Service.InstallCluster(sshManager); err != nil {
		return fmt.Errorf("failed to install RKE2 cluster: %w", err)
	}

	return nil
}

// PostCheck performs post-installation verification
func (s *KubernetesServiceImpl) PostCheck() error {
	conn := s.machineScope.Connection

	// Check if RKE2 is running
	_, _, err := conn.RunCommand("systemctl is-active rke2-server || systemctl is-active rke2-agent")
	if err != nil {
		return fmt.Errorf("RKE2 service is not running")
	}

	return nil
}

// JoinCluster joins a node to the cluster
func (s *KubernetesServiceImpl) JoinCluster(serverURL, token string) error {
	conn := s.machineScope.Connection

	// Create RKE2 agent config
	configYAML := fmt.Sprintf(`server: %s
token: %s
`, serverURL, token)

	// Write config file
	if err := conn.(*scope.SSHConnectionImpl).WriteFile(
		"/etc/rancher/rke2/config.yaml",
		configYAML,
		0600,
	); err != nil {
		return fmt.Errorf("failed to write RKE2 config: %w", err)
	}

	// Determine install script URL based on mirror configuration
	mirror := s.machineScope.ClusterScope.Cluster.Kubernetes.Mirror
	installScriptURL := "https://get.rke2.io" // Default to official
	if mirror == "cn" {
		installScriptURL = "https://pkg.rainbond.com/rke2/rke2-install.sh"
	}

	// Install RKE2 agent
	script := fmt.Sprintf(`
#!/bin/bash
set -e

# Download and install RKE2
curl -sfL %s | INSTALL_RKE2_TYPE="agent" sh -

# Enable and start service
systemctl enable rke2-agent
systemctl start rke2-agent
`, installScriptURL)

	_, stderr, err := conn.RunScript(script)
	if err != nil {
		return fmt.Errorf("failed to install RKE2 agent (stderr: %s): %w", stderr, err)
	}

	return nil
}

// GetKubeconfig retrieves the kubeconfig file
func (s *KubernetesServiceImpl) GetKubeconfig() (string, error) {
	conn := s.machineScope.Connection

	// Read kubeconfig from master node
	content, err := conn.(*scope.SSHConnectionImpl).ReadFile("/etc/rancher/rke2/rke2.yaml")
	if err != nil {
		return "", fmt.Errorf("failed to read kubeconfig: %w", err)
	}

	return content, nil
}

// WaitForReady waits for Kubernetes to be ready
func (s *KubernetesServiceImpl) WaitForReady() error {
	conn := s.machineScope.Connection
	reporter := logger.NewEventReporter("[WaitKubernetes] Wait for Kubernetes readiness", func(msg string) {
		logger.Log.Info("  " + msg)
	})

	maxRetries := 60 // 10 minutes
	for i := 0; i < maxRetries; i++ {
		// Check if kubectl works
		stdout, _, err := conn.RunCommand("export KUBECONFIG=/etc/rancher/rke2/rke2.yaml && kubectl get nodes")
		if err == nil && strings.Contains(stdout, "Ready") {
			reporter.Success(renderComponentSuccess(s.machineScope.Host.Name, "Kubernetes is ready"))
			return nil
		}

		time.Sleep(10 * time.Second)
		if i%6 == 0 {
			reporter.Update("ready", []string{
				renderKubernetesWaitLine(s.machineScope.Host.Name, i/6, maxRetries/6),
			})
		}
	}

	reporter.Failure(fmt.Sprintf("failed: [%s] Kubernetes did not become ready in time", s.machineScope.Host.Name))
	return fmt.Errorf("timeout waiting for Kubernetes to be ready")
}
