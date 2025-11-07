package registry

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"text/template"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const (
	DefaultHarborVersion = "v2.13.2"
	HarborInstallPath    = "/opt/harbor"
	HarborDataPath       = "/mnt/registry"
	HarborTmpDir         = "/tmp/harbor-install"
)

// HarborInstaller handles Harbor installation
type HarborInstaller struct {
	conn           scope.SSHConnection
	packageManager *packages.Manager
	harborConfig   v1alpha1.HarborConfig
	hostname       string
	adminPassword  string
	protocol       string // http or https
	workDir        string
}

// NewHarborInstaller creates a new Harbor installer
func NewHarborInstaller(conn scope.SSHConnection, pkgManager *packages.Manager, config v1alpha1.HarborConfig, hostname, workDir string) *HarborInstaller {
	return &HarborInstaller{
		conn:           conn,
		packageManager: pkgManager,
		harborConfig:   config,
		hostname:       hostname,
		adminPassword:  "Harbor12345", // Default password
		protocol:       "http",        // Default to HTTP
		workDir:        workDir,
	}
}

// SetAdminPassword sets the Harbor admin password
func (hi *HarborInstaller) SetAdminPassword(password string) {
	if password != "" {
		hi.adminPassword = password
	}
}

// SetProtocol sets the Harbor protocol (http or https)
func (hi *HarborInstaller) SetProtocol(protocol string) {
	if protocol == "http" || protocol == "https" {
		hi.protocol = protocol
	}
}

// Install installs Harbor
func (hi *HarborInstaller) Install() error {
	logger.Log.Info("Installing Harbor...")

	// Download and extract Harbor package
	if err := hi.downloadHarbor(); err != nil {
		return fmt.Errorf("failed to download Harbor: %w", err)
	}

	// Generate Harbor configuration
	if err := hi.generateConfig(); err != nil {
		return fmt.Errorf("failed to generate Harbor config: %w", err)
	}

	// Run Harbor installer
	if err := hi.runInstaller(); err != nil {
		return fmt.Errorf("failed to run Harbor installer: %w", err)
	}

	// Setup Harbor systemd service
	if err := hi.setupService(); err != nil {
		return fmt.Errorf("failed to setup Harbor service: %w", err)
	}

	logger.Log.Info("✓ Harbor installed successfully")
	return nil
}

// downloadHarbor uploads Harbor package from local and extracts it
func (hi *HarborInstaller) downloadHarbor() error {
	logger.Log.Info("  - Installing Harbor from local package...")

	version := hi.harborConfig.Version
	if version == "" {
		version = DefaultHarborVersion
	}

	tarballName := fmt.Sprintf("harbor-offline-installer-%s.tgz", version)

	// Get package from local offline packages
	localPath, err := hi.packageManager.GetPackagePath("harbor", tarballName)
	if err != nil {
		return fmt.Errorf("Harbor package not found. Please run 'roi download' first: %w", err)
	}

	logger.Log.Infof("  - Found Harbor package: %s", localPath)

	// Create temp directory
	if _, _, err := hi.conn.RunCommand(fmt.Sprintf("mkdir -p %s", HarborTmpDir)); err != nil {
		return fmt.Errorf("failed to create temp directory: %w", err)
	}

	// Upload to remote host
	remoteTarball := filepath.Join(HarborTmpDir, tarballName)
	logger.Log.Info("  - Uploading Harbor package to remote host...")
	if err := hi.conn.Upload(localPath, remoteTarball); err != nil {
		return fmt.Errorf("failed to upload Harbor package: %w", err)
	}

	// Extract Harbor
	logger.Log.Info("  - Extracting Harbor...")
	script := fmt.Sprintf(`#!/bin/bash
set -e

# Create installation directory
mkdir -p $(dirname %s)
cd $(dirname %s)

# Extract Harbor
echo "Extracting Harbor..."
tar -xzf %s
rm -f %s

echo "Harbor package prepared successfully"
`, HarborInstallPath, HarborInstallPath, remoteTarball, remoteTarball)

	if _, stderr, err := hi.conn.RunScript(script); err != nil {
		return fmt.Errorf("failed to extract Harbor package (stderr: %s): %w", stderr, err)
	}

	return nil
}

// generateConfig generates harbor.yml configuration
func (hi *HarborInstaller) generateConfig() error {
	logger.Log.Info("  - Generating Harbor configuration...")

	// Determine data directory
	dataDir := HarborDataPath
	if hi.harborConfig.DataDir != "" {
		dataDir = hi.harborConfig.DataDir
	}

	// Determine hostname (domain or IP)
	hostname := hi.hostname
	if hi.harborConfig.Domain != "" {
		hostname = hi.harborConfig.Domain
	}

	// Prepare template data
	data := map[string]interface{}{
		"Hostname":      hostname,
		"Protocol":      hi.protocol,
		"CertPath":      filepath.Join("/etc/ssl/registry/ssl", hi.hostname+".crt"),
		"KeyPath":       filepath.Join("/etc/ssl/registry/ssl", hi.hostname+".key"),
		"AdminPassword": hi.adminPassword,
		"DBPassword":    generateRandomPassword(),
		"DataVolume":    dataDir,
	}

	// Generate harbor.yml from template
	harborYML, err := renderTemplate(HarborYMLTemplate, data)
	if err != nil {
		return fmt.Errorf("failed to render Harbor config template: %w", err)
	}

	// Write harbor.yml to remote
	configPath := filepath.Join(HarborInstallPath, "harbor.yml")
	if err := hi.conn.(*scope.SSHConnectionImpl).WriteFile(configPath, harborYML, 0644); err != nil {
		return fmt.Errorf("failed to write Harbor config: %w", err)
	}

	// Create data directory
	if _, _, err := hi.conn.RunCommand(fmt.Sprintf("mkdir -p %s", HarborDataPath)); err != nil {
		return fmt.Errorf("failed to create Harbor data directory: %w", err)
	}

	return nil
}

// runInstaller runs Harbor's install.sh script
func (hi *HarborInstaller) runInstaller() error {
	logger.Log.Info("  - Running Harbor installer (this may take 5-10 minutes)...")

	script := fmt.Sprintf(`#!/bin/bash
set -e
cd %s

# Set TERM to avoid tput errors
export TERM=xterm

# Run Harbor installer with Trivy
./install.sh --with-trivy

echo "Harbor installer completed"
`, HarborInstallPath)

	// This may take a long time, so increase timeout
	if _, stderr, err := hi.conn.RunScript(script); err != nil {
		return fmt.Errorf("failed to run Harbor installer (stderr: %s): %w", stderr, err)
	}

	return nil
}

// setupService sets up Harbor systemd service
func (hi *HarborInstaller) setupService() error {
	logger.Log.Info("  - Setting up Harbor systemd service...")

	// Generate service file
	data := map[string]string{
		"InstallPath": HarborInstallPath,
	}
	serviceContent, err := renderTemplate(HarborServiceTemplate, data)
	if err != nil {
		return fmt.Errorf("failed to render service template: %w", err)
	}

	// Write service file
	servicePath := "/etc/systemd/system/harbor.service"
	if err := hi.conn.(*scope.SSHConnectionImpl).WriteFile(servicePath, serviceContent, 0644); err != nil {
		return fmt.Errorf("failed to write Harbor service file: %w", err)
	}

	// Stop Harbor containers started by install.sh
	hi.conn.RunCommand(fmt.Sprintf("cd %s && docker-compose down", HarborInstallPath))

	// Enable and start Harbor service
	commands := []string{
		"systemctl daemon-reload",
		"systemctl enable harbor",
		"systemctl restart harbor",
	}

	for _, cmd := range commands {
		if _, stderr, err := hi.conn.RunCommand(cmd); err != nil {
			return fmt.Errorf("failed to run command '%s' (stderr: %s): %w", cmd, stderr, err)
		}
	}

	// Wait for Harbor to be ready
	logger.Log.Info("  - Waiting for Harbor to be ready...")
	if err := hi.waitForHarbor(); err != nil {
		return fmt.Errorf("Harbor failed to start: %w", err)
	}

	return nil
}

// waitForHarbor waits for Harbor to be ready
func (hi *HarborInstaller) waitForHarbor() error {
	maxRetries := 60 // 5 minutes (60 * 5s)

	for i := 0; i < maxRetries; i++ {
		// Check if Harbor containers are running
		stdout, _, err := hi.conn.RunCommand(fmt.Sprintf(
			"cd %s && docker-compose ps | grep -c 'Up' || true",
			HarborInstallPath,
		))

		if err == nil {
			runningCount := strings.TrimSpace(stdout)
			// Harbor typically has 8-10 containers
			if runningCount >= "8" {
				logger.Log.Info("  ✓ Harbor is ready")
				return nil
			}
		}

		time.Sleep(5 * time.Second)
		if i%12 == 0 && i > 0 { // Print progress every minute
			logger.Log.Infof("    ... still waiting (%d/%d)", i/12, maxRetries/12)
		}
	}

	return fmt.Errorf("timeout waiting for Harbor to be ready")
}

// CheckHarbor checks if Harbor is running
func (hi *HarborInstaller) CheckHarbor() error {
	stdout, stderr, err := hi.conn.RunCommand(fmt.Sprintf(
		"cd %s && docker-compose ps",
		HarborInstallPath,
	))

	if err != nil {
		return fmt.Errorf("failed to check Harbor status (stderr: %s): %w", stderr, err)
	}

	if !strings.Contains(stdout, "Up") {
		return fmt.Errorf("Harbor containers are not running")
	}

	return nil
}

// GetAccessInfo returns Harbor access information
func (hi *HarborInstaller) GetAccessInfo() map[string]string {
	return map[string]string{
		"url":      fmt.Sprintf("%s://%s", hi.protocol, hi.hostname),
		"username": "admin",
		"password": hi.adminPassword,
	}
}

// renderTemplate renders a template with given data
func renderTemplate(tmpl string, data interface{}) (string, error) {
	t, err := template.New("config").Parse(tmpl)
	if err != nil {
		return "", fmt.Errorf("failed to parse template: %w", err)
	}

	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("failed to execute template: %w", err)
	}

	return buf.String(), nil
}

// generateRandomPassword generates a random password for database
func generateRandomPassword() string {
	// For simplicity, use a fixed strong password
	// In production, consider using crypto/rand
	return "HarborDB@2024!"
}
