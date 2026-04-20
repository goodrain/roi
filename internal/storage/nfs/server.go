package nfs

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// PreCheckServer performs pre-installation checks for NFS server
func (s *Service) PreCheckServer(conn scope.SSHConnection) error {
	sharePath := s.config.SharePath

	logger.Log.Info("Checking NFS server requirements...")

	// Check if share path parent directory exists and is writable
	parentDir := sharePath
	if len(sharePath) > 1 {
		// Get parent directory
		for i := len(sharePath) - 1; i >= 0; i-- {
			if sharePath[i] == '/' && i > 0 {
				parentDir = sharePath[:i]
				break
			}
		}
	}

	// Check parent directory accessibility
	stdout, _, err := conn.RunCommand(fmt.Sprintf("test -w %s && echo 'ok' || echo 'not writable'", parentDir))
	if err == nil && stdout != "ok\n" {
		logger.Log.Warnf("Parent directory %s may not be writable, will try to create anyway", parentDir)
	}

	logger.Log.Info("✓ NFS server pre-check passed")
	return nil
}

// InstallServer installs and configures NFS server
func (s *Service) InstallServer(conn scope.SSHConnection) error {
	sharePath := s.config.SharePath

	logger.Log.Debug("Installing NFS server...")

	// Step 0: Check if NFS server is already installed and running
	stdout, _, _ := conn.RunCommand("systemctl is-active nfs-server 2>/dev/null || systemctl is-active nfs-kernel-server 2>/dev/null")
	if stdout == "active\n" {
		logger.Log.Debug("NFS server is already running, checking configuration...")

		// Check if export already exists
		exportExists, _, _ := conn.RunCommand(fmt.Sprintf("exportfs | grep -q '%s' && echo 'exists' || echo 'not found'", sharePath))

		// Check if share directory exists (using [ -d ] syntax for better compatibility)
		dirExists, _, _ := conn.RunCommand(fmt.Sprintf("[ -d %s ] && echo 'exists' || echo 'not found'", sharePath))

		if exportExists == "exists\n" && dirExists == "exists\n" {
			logger.Log.Infof("✓ NFS server already configured with share path: %s", sharePath)
			return nil
		}

		if exportExists == "exists\n" && dirExists != "exists\n" {
			logger.Log.Warnf("NFS export configured but directory %s does not exist, will recreate", sharePath)
		} else if exportExists != "exists\n" && dirExists == "exists\n" {
			logger.Log.Warnf("Directory %s exists but NFS export not configured, will update exports", sharePath)
		}

		logger.Log.Debug("NFS server is running but share path not fully configured, updating configuration...")
	}

	// Step 1: Try to install NFS packages automatically
	logger.Log.Debug("Installing NFS packages...")
	installScript := `
# Try yum (RHEL/CentOS)
if command -v yum &>/dev/null; then
    yum install -y nfs-utils rpcbind
# Try apt (Ubuntu/Debian)
elif command -v apt-get &>/dev/null; then
    apt-get update -qq
    apt-get install -y nfs-kernel-server nfs-common rpcbind
fi
`
	_, _, installErr := conn.RunScript(installScript)
	if installErr != nil {
		logger.Log.Warn("Auto-install failed, please ensure NFS packages are manually installed:")
		logger.Log.Warn("    - CentOS/RHEL: yum install -y nfs-utils rpcbind")
		logger.Log.Warn("    - Ubuntu: apt install -y nfs-kernel-server nfs-common rpcbind")
	}

	// Step 2: Start and enable rpcbind
	logger.Log.Debug("Starting rpcbind service...")
	_, stderr, err := conn.RunCommand("systemctl start rpcbind && systemctl enable rpcbind")
	if err != nil {
		logger.Log.Errorf("Failed to start rpcbind - stderr: %s", stderr)
		return fmt.Errorf("failed to start rpcbind service: %w", err)
	}

	// Verify rpcbind is running
	stdout, _, err = conn.RunCommand("systemctl is-active rpcbind")
	if err != nil || stdout != "active\n" {
		return fmt.Errorf("rpcbind service is not active")
	}
	logger.Log.Debug("rpcbind service started")

	// Step 3: Start and enable NFS server
	logger.Log.Debug("Starting NFS server service...")
	script := `
set -e

# Try different NFS service names
if systemctl list-unit-files | grep -q nfs-server.service; then
    systemctl start nfs-server
    systemctl enable nfs-server
elif systemctl list-unit-files | grep -q nfs-kernel-server.service; then
    systemctl start nfs-kernel-server
    systemctl enable nfs-kernel-server
else
    echo "NFS server service not found"
    exit 1
fi
`
	stdout, stderr, err = conn.RunScript(script)
	if err != nil {
		logger.Log.Errorf("Failed to start NFS server - stdout: %s, stderr: %s", stdout, stderr)
		return fmt.Errorf("failed to start NFS server service: %w", err)
	}

	// Wait a moment for service to fully start
	conn.RunCommand("sleep 2")

	// Verify NFS server is running (check if service is active, including "active (exited)" for SysV services)
	checkScript := `
if systemctl list-unit-files | grep -q nfs-server.service; then
    systemctl is-active nfs-server >/dev/null 2>&1 && echo "ok" || echo "failed"
elif systemctl list-unit-files | grep -q nfs-kernel-server.service; then
    # For nfs-kernel-server, check if service shows "Active: active"
    if systemctl status nfs-kernel-server 2>&1 | grep -q "Active: active"; then
        echo "ok"
    else
        echo "failed"
    fi
else
    echo "not_found"
fi
`
	stdout, _, _ = conn.RunScript(checkScript)
	if stdout != "ok\n" {
		// Get detailed status for debugging
		status1, _, _ := conn.RunCommand("systemctl status nfs-server 2>&1 || echo 'nfs-server not found'")
		status2, _, _ := conn.RunCommand("systemctl status nfs-kernel-server 2>&1 || echo 'nfs-kernel-server not found'")
		logger.Log.Errorf("NFS server service is not active\nnfs-server status:\n%s\nnfs-kernel-server status:\n%s", status1, status2)
		return fmt.Errorf("NFS server service is not active (see logs above for details)")
	}
	logger.Log.Debug("NFS server service started")

	// Step 4: Create share directory
	logger.Log.Debugf("Creating NFS share directory: %s", sharePath)
	_, stderr, err = conn.RunCommand(fmt.Sprintf("mkdir -p %s && chmod 777 %s", sharePath, sharePath))
	if err != nil {
		logger.Log.Errorf("Failed to create share directory - stderr: %s", stderr)
		return fmt.Errorf("failed to create share directory: %w", err)
	}
	logger.Log.Debug("Share directory created")

	// Step 5: Configure NFS exports
	logger.Log.Debugf("Configuring NFS exports for %s", sharePath)
	exportEntry := fmt.Sprintf("%s *(rw,sync,no_root_squash,no_subtree_check)", sharePath)
	script = fmt.Sprintf(`
set -e

# Check if export already exists
if ! grep -q "^%s " /etc/exports; then
    echo "%s" >> /etc/exports
    echo "Export added"
else
    echo "Export already exists"
fi

# Apply exports
exportfs -ra

# Verify export
if ! exportfs | grep -q "%s"; then
    echo "Failed to export share"
    exit 1
fi
`, sharePath, exportEntry, sharePath)

	stdout, stderr, err = conn.RunScript(script)
	if err != nil {
		logger.Log.Errorf("Failed to configure NFS exports - stdout: %s, stderr: %s", stdout, stderr)
		return fmt.Errorf("failed to configure NFS exports: %w", err)
	}
	logger.Log.Debug("NFS exports configured")

	logger.Log.Infof("✓ NFS server setup completed - share path: %s", sharePath)
	return nil
}

// PostCheckServer verifies NFS server is working correctly
func (s *Service) PostCheckServer(conn scope.SSHConnection) error {
	sharePath := s.config.SharePath

	logger.Log.Info("Verifying NFS server configuration...")

	// Check if rpcbind is running
	stdout, _, err := conn.RunCommand("systemctl is-active rpcbind")
	if err != nil || stdout != "active\n" {
		return fmt.Errorf("rpcbind service is not running")
	}

	// Check if NFS server is running
	stdout, _, _ = conn.RunCommand("systemctl is-active nfs-server 2>/dev/null || systemctl is-active nfs-kernel-server 2>/dev/null")
	if stdout != "active\n" {
		return fmt.Errorf("NFS server service is not running")
	}

	// Check if share directory exists
	stdout, _, err = conn.RunCommand(fmt.Sprintf("[ -d %s ] && echo 'exists' || echo 'not found'", sharePath))
	if err != nil || stdout != "exists\n" {
		return fmt.Errorf("share directory %s does not exist", sharePath)
	}

	// Check if export is active
	stdout, _, err = conn.RunCommand(fmt.Sprintf("exportfs | grep -q '%s' && echo 'ok' || echo 'not exported'", sharePath))
	if err != nil || stdout != "ok\n" {
		return fmt.Errorf("NFS export for %s is not active", sharePath)
	}

	logger.Log.Info("✓ NFS server verification passed")
	return nil
}

// InstallClient installs NFS client packages on a node
func (s *Service) InstallClient(conn scope.SSHConnection) error {
	logger.Log.Info("Installing NFS client packages...")

	// Check if NFS client is already installed
	stdout, _, _ := conn.RunCommand("command -v mount.nfs")
	if stdout != "" {
		logger.Log.Info("✓ NFS client already installed")
		return nil
	}

	// Try to install NFS client packages automatically via package manager
	logger.Log.Info("Installing NFS client packages via package manager...")
	installScript := `
# Try yum (RHEL/CentOS)
if command -v yum &>/dev/null; then
    yum install -y nfs-utils rpcbind
# Try apt (Ubuntu/Debian)
elif command -v apt-get &>/dev/null; then
    apt-get update -qq
    apt-get install -y nfs-common rpcbind
fi
`
	_, _, installErr := conn.RunScript(installScript)
	if installErr != nil {
		logger.Log.Warn("Auto-install failed, please ensure NFS client packages are manually installed:")
		logger.Log.Warn("    - CentOS/RHEL: yum install -y nfs-utils rpcbind")
		logger.Log.Warn("    - Ubuntu: apt install -y nfs-common rpcbind")
		return fmt.Errorf("failed to install NFS client packages: %w", installErr)
	}

	// Verify installation
	stdout, _, _ = conn.RunCommand("command -v mount.nfs")
	if stdout == "" {
		logger.Log.Warn("NFS client installation may have failed. Please manually install:")
		logger.Log.Warn("    - CentOS/RHEL: yum install -y nfs-utils rpcbind")
		logger.Log.Warn("    - Ubuntu: apt install -y nfs-common rpcbind")
		return fmt.Errorf("NFS client installation verification failed: mount.nfs command not found")
	}

	logger.Log.Info("✓ NFS client packages installed")
	return nil
}

// GetServerStatus returns the current status of NFS server
func (s *Service) GetServerStatus(conn scope.SSHConnection) (*ServerStatus, error) {
	status := &ServerStatus{
		SharePath: s.config.SharePath,
	}

	// Check rpcbind
	stdout, _, _ := conn.RunCommand("systemctl is-active rpcbind")
	status.RpcbindRunning = (stdout == "active\n")

	// Check NFS server
	stdout, _, _ = conn.RunCommand("systemctl is-active nfs-server 2>/dev/null || systemctl is-active nfs-kernel-server 2>/dev/null")
	status.NfsRunning = (stdout == "active\n")

	// Check exports
	stdout, _, _ = conn.RunCommand("exportfs")
	if stdout != "" {
		status.ExportActive = true
		// Parse exports (simplified)
		status.Exports = []string{stdout}
	}

	return status, nil
}
