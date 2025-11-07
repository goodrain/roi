package registry

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const (
	DefaultDockerVersion        = "28.3.1"
	DefaultDockerComposeVersion = "v2.40.3"

	// Installation paths
	DockerBinDir = "/usr/local/bin"
	DockerTmpDir = "/tmp/docker-install"
)

// DockerInstaller handles Docker and Docker Compose installation
type DockerInstaller struct {
	conn           scope.SSHConnection
	packageManager *packages.Manager
	harborAddress  string
}

// NewDockerInstaller creates a new Docker installer
func NewDockerInstaller(conn scope.SSHConnection, pkgManager *packages.Manager, harborAddress string) *DockerInstaller {
	return &DockerInstaller{
		conn:           conn,
		packageManager: pkgManager,
		harborAddress:  harborAddress,
	}
}

// Install installs Docker and Docker Compose using binary files
func (di *DockerInstaller) Install() error {
	// Check if Docker is already installed
	stdout, _, err := di.conn.RunCommand("docker --version 2>/dev/null")
	if err == nil && strings.Contains(stdout, "Docker version") {
		logger.Log.Info("Docker is already installed, skipping installation")
		return di.InstallDockerCompose()
	}

	logger.Log.Info("Installing Docker from binary...")

	// Create temp directory
	if _, _, err := di.conn.RunCommand(fmt.Sprintf("mkdir -p %s", DockerTmpDir)); err != nil {
		return fmt.Errorf("failed to create temp directory: %w", err)
	}
	defer di.conn.RunCommand(fmt.Sprintf("rm -rf %s", DockerTmpDir))

	// Install Docker binaries
	if err := di.installDockerBinary(); err != nil {
		return fmt.Errorf("failed to install Docker binaries: %w", err)
	}

	// Configure Docker daemon
	if err := di.configureDocker(); err != nil {
		return fmt.Errorf("failed to configure Docker: %w", err)
	}

	// Install containerd service (Docker depends on it)
	if err := di.setupContainerd(); err != nil {
		return fmt.Errorf("failed to setup containerd: %w", err)
	}

	// Setup Docker service
	if err := di.setupDockerService(); err != nil {
		return fmt.Errorf("failed to setup Docker service: %w", err)
	}

	// Install Docker Compose
	if err := di.InstallDockerCompose(); err != nil {
		return fmt.Errorf("failed to install Docker Compose: %w", err)
	}

	logger.Log.Info("✓ Docker and Docker Compose installed successfully")
	return nil
}

// installDockerBinary installs Docker from local offline package
func (di *DockerInstaller) installDockerBinary() error {
	logger.Log.Info("  - Installing Docker binary from local package...")

	version := DefaultDockerVersion
	tarballName := fmt.Sprintf("docker-%s.tgz", version)

	// Get package from local offline packages
	localPath, err := di.packageManager.GetPackagePath("harbor", tarballName)
	if err != nil {
		return fmt.Errorf("Docker package not found. Please run 'roi download' first: %w", err)
	}

	logger.Log.Infof("  - Found Docker package: %s", localPath)

	// Upload to remote host
	remoteTarball := filepath.Join(DockerTmpDir, tarballName)
	logger.Log.Info("  - Uploading Docker package to remote host...")
	if err := di.conn.Upload(localPath, remoteTarball); err != nil {
		return fmt.Errorf("failed to upload Docker package: %w", err)
	}

	// Extract and install
	logger.Log.Info("  - Extracting Docker binaries...")
	script := fmt.Sprintf(`#!/bin/bash
set -e

cd %s

# Extract Docker binaries
echo "Extracting Docker binaries..."
tar -xzf %s

# Move binaries to /usr/local/bin
if [ -d docker ]; then
    chmod +x docker/*
    mv docker/* %s/
    rm -rf docker
    echo "Docker binaries installed successfully"
else
    echo "Error: docker directory not found after extraction"
    exit 1
fi
`, DockerTmpDir, tarballName, DockerBinDir)

	if _, stderr, err := di.conn.RunScript(script); err != nil {
		return fmt.Errorf("failed to install Docker binaries (stderr: %s): %w", stderr, err)
	}

	// Create symlinks in /usr/bin for compatibility
	di.conn.RunCommand(fmt.Sprintf("ln -sf %s/docker /usr/bin/docker 2>/dev/null || true", DockerBinDir))
	di.conn.RunCommand(fmt.Sprintf("ln -sf %s/dockerd /usr/bin/dockerd 2>/dev/null || true", DockerBinDir))
	di.conn.RunCommand(fmt.Sprintf("ln -sf %s/containerd /usr/bin/containerd 2>/dev/null || true", DockerBinDir))

	logger.Log.Info("  ✓ Docker binaries installed")
	return nil
}

// configureDocker configures Docker daemon
func (di *DockerInstaller) configureDocker() error {
	logger.Log.Info("  - Configuring Docker daemon...")

	// Create Docker config directory
	if _, _, err := di.conn.RunCommand("mkdir -p /etc/docker"); err != nil {
		return fmt.Errorf("failed to create Docker config directory: %w", err)
	}

	// Write daemon.json with Harbor address in insecure-registries
	var daemonJSON string
	if di.harborAddress != "" {
		// Add Harbor address to insecure-registries
		daemonJSON = fmt.Sprintf(`{
  "insecure-registries": ["%s"]
}
`, di.harborAddress)
	} else {
		// No Harbor address, use empty array
		daemonJSON = DockerDaemonJSONTemplate
	}

	if err := di.conn.(*scope.SSHConnectionImpl).WriteFile("/etc/docker/daemon.json", daemonJSON, 0644); err != nil {
		return fmt.Errorf("failed to write Docker daemon.json: %w", err)
	}

	return nil
}

// setupContainerd sets up containerd service
func (di *DockerInstaller) setupContainerd() error {
	logger.Log.Info("  - Setting up containerd service...")

	// Check if containerd binary exists (it's included in Docker tarball)
	if _, _, err := di.conn.RunCommand("which containerd"); err != nil {
		logger.Log.Warn("containerd binary not found, Docker tarball should include it")
		// containerd is included in Docker binary package, no separate installation needed
	}

	// Create containerd config directory
	if _, _, err := di.conn.RunCommand("mkdir -p /etc/containerd"); err != nil {
		return fmt.Errorf("failed to create containerd config directory: %w", err)
	}

	// Generate default containerd config
	di.conn.RunCommand("containerd config default > /etc/containerd/config.toml 2>/dev/null || true")

	// Write containerd systemd service
	service := ContainerdServiceTemplate
	if err := di.conn.(*scope.SSHConnectionImpl).WriteFile("/etc/systemd/system/containerd.service", service, 0644); err != nil {
		return fmt.Errorf("failed to write containerd service file: %w", err)
	}

	// Enable and start containerd
	commands := []string{
		"systemctl daemon-reload",
		"systemctl enable containerd",
		"systemctl restart containerd",
	}

	for _, cmd := range commands {
		if _, stderr, err := di.conn.RunCommand(cmd); err != nil {
			return fmt.Errorf("failed to run command '%s' (stderr: %s): %w", cmd, stderr, err)
		}
	}

	return nil
}

// setupDockerService sets up Docker systemd service
func (di *DockerInstaller) setupDockerService() error {
	logger.Log.Info("  - Setting up Docker service...")

	// Update Docker service template to use correct binary path
	serviceContent := strings.ReplaceAll(DockerServiceTemplate, "/usr/bin/dockerd", fmt.Sprintf("%s/dockerd", DockerBinDir))

	// Write Docker systemd service
	if err := di.conn.(*scope.SSHConnectionImpl).WriteFile("/etc/systemd/system/docker.service", serviceContent, 0644); err != nil {
		return fmt.Errorf("failed to write Docker service file: %w", err)
	}

	// Create Docker socket service
	socketService := `[Unit]
Description=Docker Socket for the API

[Socket]
ListenStream=/var/run/docker.sock
SocketMode=0660
SocketUser=root
SocketGroup=docker

[Install]
WantedBy=sockets.target
`
	if err := di.conn.(*scope.SSHConnectionImpl).WriteFile("/etc/systemd/system/docker.socket", socketService, 0644); err != nil {
		return fmt.Errorf("failed to write Docker socket file: %w", err)
	}

	// Create docker group if not exists
	di.conn.RunCommand("groupadd docker 2>/dev/null || true")

	// Enable and start Docker
	// Stop old service first (ignore error)
	di.conn.RunCommand("systemctl stop docker.service")

	commands := []string{
		"systemctl daemon-reload",
		"systemctl enable docker.socket",
		"systemctl enable docker",
		"systemctl start docker.socket",  // 启动 socket（会自动启动 service）
	}

	for _, cmd := range commands {
		if _, stderr, err := di.conn.RunCommand(cmd); err != nil {
			return fmt.Errorf("failed to run command '%s' (stderr: %s): %w", cmd, stderr, err)
		}
	}

	// Wait for Docker to be ready
	logger.Log.Info("  - Waiting for Docker to be ready...")
	if _, _, err := di.conn.RunCommand("timeout 30 sh -c 'until docker ps >/dev/null 2>&1; do sleep 1; done'"); err != nil {
		return fmt.Errorf("Docker failed to start: %w", err)
	}

	logger.Log.Info("  ✓ Docker service started")
	return nil
}

// InstallDockerCompose installs Docker Compose binary from local offline package
func (di *DockerInstaller) InstallDockerCompose() error {
	// Check if docker-compose is already installed
	stdout, _, err := di.conn.RunCommand("docker-compose version 2>/dev/null || /usr/local/bin/docker-compose version 2>/dev/null")
	if err == nil && strings.Contains(stdout, "version") {
		logger.Log.Info("Docker Compose is already installed")
		return nil
	}

	logger.Log.Info("  - Installing Docker Compose from local package...")

	// Detect architecture
	arch := "x86_64"
	stdout, _, err = di.conn.RunCommand("uname -m")
	if err == nil {
		arch = strings.TrimSpace(stdout)
	}

	// Map architecture to Docker Compose binary name
	composeArch := arch
	if arch == "aarch64" {
		composeArch = "aarch64"
	} else if arch == "x86_64" {
		composeArch = "x86_64"
	}

	version := DefaultDockerComposeVersion
	binaryName := fmt.Sprintf("docker-compose-%s-linux-%s", version, composeArch)

	// Get package from local offline packages
	localPath, err := di.packageManager.GetPackagePath("harbor", binaryName)
	if err != nil {
		return fmt.Errorf("Docker Compose package not found. Please run 'roi download' first: %w", err)
	}

	logger.Log.Infof("  - Found Docker Compose package: %s", localPath)

	// Upload to remote host
	remoteBinary := filepath.Join(DockerTmpDir, "docker-compose")
	logger.Log.Info("  - Uploading Docker Compose to remote host...")
	if err := di.conn.Upload(localPath, remoteBinary); err != nil {
		return fmt.Errorf("failed to upload Docker Compose: %w", err)
	}

	// Install binary
	script := fmt.Sprintf(`#!/bin/bash
set -e

# Install binary
chmod +x %s
mv %s /usr/local/bin/docker-compose

# Create symlink for compatibility
ln -sf /usr/local/bin/docker-compose /usr/bin/docker-compose 2>/dev/null || true

# Verify installation
/usr/local/bin/docker-compose version

echo "Docker Compose installed successfully"
`, remoteBinary, remoteBinary)

	if _, stderr, err := di.conn.RunScript(script); err != nil {
		return fmt.Errorf("failed to install Docker Compose (stderr: %s): %w", stderr, err)
	}

	logger.Log.Info("  ✓ Docker Compose installed")
	return nil
}

// CheckDocker checks if Docker is running
func (di *DockerInstaller) CheckDocker() error {
	stdout, stderr, err := di.conn.RunCommand("docker ps")
	if err != nil {
		return fmt.Errorf("Docker is not running (stderr: %s): %w", stderr, err)
	}

	if !strings.Contains(stdout, "CONTAINER ID") {
		return fmt.Errorf("Docker ps output is unexpected")
	}

	return nil
}

// generateServiceFile generates a systemd service file from template
func generateServiceFile(tmpl string, data interface{}) (string, error) {
	t, err := template.New("service").Parse(tmpl)
	if err != nil {
		return "", fmt.Errorf("failed to parse template: %w", err)
	}

	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("failed to execute template: %w", err)
	}

	return buf.String(), nil
}
