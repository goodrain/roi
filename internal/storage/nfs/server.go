package nfs

import (
	"fmt"
	"strings"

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

	logger.Log.Info("Installing NFS server...")

	// Step 0: Check if NFS server is already installed and running
	stdout, _, _ := conn.RunCommand("systemctl is-active nfs-server 2>/dev/null || systemctl is-active nfs-kernel-server 2>/dev/null")
	if stdout == "active\n" {
		logger.Log.Info("NFS server is already running, checking configuration...")

		// Check if export already exists
		stdout, _, _ := conn.RunCommand(fmt.Sprintf("exportfs | grep -q '%s' && echo 'exists' || echo 'not found'", sharePath))
		if stdout == "exists\n" {
			logger.Log.Infof("✓ NFS server already configured with share path: %s", sharePath)
			return nil
		}

		logger.Log.Info("NFS server is running but share path not configured, updating configuration...")
	}

	// Step 1: Install NFS server packages using repository manager
	logger.Log.Info("Setting up repository and installing NFS packages...")

	// Detect OS type
	osID, _, _ := conn.RunCommand("cat /etc/os-release | grep '^ID=' | cut -d'=' -f2 | tr -d '\"'")
	osID = strings.TrimSpace(osID)

	var isRHEL bool
	var packageFile string
	var packageDir string

	// Determine OS type and package info
	if osID == "centos" || osID == "rhel" || osID == "rocky" || osID == "almalinux" || osID == "anolis" || osID == "alinux" || osID == "alios" || osID == "fedora" {
		isRHEL = true
		packageFile = "centos-nfs-lvm-packages.tar.gz"
		packageDir = "centos-nfs-lvm-packages"
		logger.Log.Info("Detected RHEL-based system")
	} else {
		isRHEL = false
		packageFile = "ubuntu-nfs-lvm-packages.tar.gz"
		packageDir = "ubuntu-nfs-lvm-packages"
		logger.Log.Info("Detected Ubuntu system")
	}

	// Install NFS packages
	logger.Log.Info("Installing NFS server packages...")
	if err := installNFSPackages(conn, isRHEL, packageFile, packageDir); err != nil {
		return fmt.Errorf("failed to install NFS packages: %w", err)
	}
	logger.Log.Info("✓ NFS server packages installed")

	// Step 2: Start and enable rpcbind
	logger.Log.Info("Starting rpcbind service...")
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
	logger.Log.Info("✓ rpcbind service started")

	// Step 3: Start and enable NFS server
	logger.Log.Info("Starting NFS server service...")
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
	logger.Log.Info("✓ NFS server service started")

	// Step 4: Configure firewall (if firewalld is running)
	logger.Log.Info("Configuring firewall rules...")
	stdout, _, err = conn.RunCommand("systemctl is-active firewalld 2>/dev/null || echo 'inactive'")
	if stdout == "active\n" {
		logger.Log.Info("Firewalld is active, adding NFS rules...")
		script = `
set -e
firewall-cmd --permanent --add-service=nfs
firewall-cmd --permanent --add-service=rpc-bind
firewall-cmd --permanent --add-service=mountd
firewall-cmd --reload
`
		_, stderr, err = conn.RunScript(script)
		if err != nil {
			logger.Log.Warnf("Failed to configure firewall rules (stderr: %s), continuing anyway", stderr)
		} else {
			logger.Log.Info("✓ Firewall rules configured")
		}
	} else {
		logger.Log.Info("Firewalld is not active, skipping firewall configuration")
	}

	// Step 5: Create share directory
	logger.Log.Infof("Creating NFS share directory: %s", sharePath)
	_, stderr, err = conn.RunCommand(fmt.Sprintf("mkdir -p %s && chmod 777 %s", sharePath, sharePath))
	if err != nil {
		logger.Log.Errorf("Failed to create share directory - stderr: %s", stderr)
		return fmt.Errorf("failed to create share directory: %w", err)
	}
	logger.Log.Info("✓ Share directory created")

	// Step 6: Configure NFS exports
	logger.Log.Infof("Configuring NFS exports for %s", sharePath)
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
	logger.Log.Info("✓ NFS exports configured")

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
	stdout, _, err = conn.RunCommand(fmt.Sprintf("test -d %s && echo 'exists' || echo 'not found'", sharePath))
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

	// Detect OS type
	osID, _, _ := conn.RunCommand("cat /etc/os-release | grep '^ID=' | cut -d'=' -f2 | tr -d '\"'")
	osID = strings.TrimSpace(osID)

	var isRHEL bool
	var packageFile string
	var packageDir string

	// Determine OS type and package info
	if osID == "centos" || osID == "rhel" || osID == "rocky" || osID == "almalinux" || osID == "anolis" || osID == "alinux" || osID == "alios" || osID == "fedora" {
		isRHEL = true
		packageFile = "centos-nfs-lvm-packages.tar.gz"
		packageDir = "centos-nfs-lvm-packages"
		logger.Log.Info("Detected RHEL-based system")
	} else {
		isRHEL = false
		packageFile = "ubuntu-nfs-lvm-packages.tar.gz"
		packageDir = "ubuntu-nfs-lvm-packages"
		logger.Log.Info("Detected Ubuntu system")
	}

	// Install NFS client packages
	logger.Log.Info("Installing NFS client packages...")
	if err := installNFSPackages(conn, isRHEL, packageFile, packageDir); err != nil {
		return fmt.Errorf("failed to install NFS client packages: %w", err)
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

// installNFSPackages uploads and installs NFS packages from local tar.gz archive
func installNFSPackages(conn scope.SSHConnection, isRHEL bool, packageFile, packageDir string) error {
	// Check if packages are already installed
	if isRHEL {
		// Check for nfs-utils on RHEL-based systems
		stdout, _, _ := conn.RunCommand("rpm -q nfs-utils 2>/dev/null")
		if stdout != "" && !strings.Contains(stdout, "not installed") {
			logger.Log.Info("✓ NFS packages already installed")
			return nil
		}
	} else {
		// Check for nfs-kernel-server or nfs-common on Ubuntu
		stdout, _, _ := conn.RunCommand("dpkg -l nfs-kernel-server 2>/dev/null | grep -q '^ii' && echo 'installed' || dpkg -l nfs-common 2>/dev/null | grep -q '^ii' && echo 'installed'")
		if strings.Contains(stdout, "installed") {
			logger.Log.Info("✓ NFS packages already installed")
			return nil
		}
	}

	// Local package path (from offline-packages directory)
	localPackagePath := fmt.Sprintf("./offline-packages/%s", packageFile)

	// Remote package path in /tmp
	remotePackagePath := fmt.Sprintf("/tmp/%s", packageFile)

	// Upload package file to remote host
	logger.Log.Infof("Uploading package %s to remote host...", packageFile)
	if err := conn.Upload(localPackagePath, remotePackagePath); err != nil {
		return fmt.Errorf("failed to upload package: %w", err)
	}
	logger.Log.Info("✓ Package uploaded")

	// Extract package in /tmp
	logger.Log.Info("Extracting packages...")
	extractCmd := fmt.Sprintf("cd /tmp && tar -xzf %s", packageFile)
	_, stderr, err := conn.RunCommand(extractCmd)
	if err != nil {
		return fmt.Errorf("failed to extract package: %s", stderr)
	}
	logger.Log.Info("✓ Packages extracted")

	// Install packages
	logger.Log.Info("Installing packages...")
	var installCmd string
	if isRHEL {
		// For CentOS/RHEL: use rpm to install all .rpm files
		installCmd = fmt.Sprintf("cd /tmp/%s && rpm -Uvh --replacepkgs *.rpm 2>&1 || true", packageDir)
	} else {
		// For Ubuntu: use dpkg to install all .deb files
		installCmd = fmt.Sprintf("cd /tmp/%s && dpkg -i *.deb 2>&1 || true", packageDir)
	}

	stdout, stderr, err := conn.RunCommand(installCmd)
	if err != nil {
		logger.Log.Warnf("Package installation had warnings: %s", stderr)
		// Don't fail - some packages might already be installed
	}

	if stdout != "" {
		logger.Log.Debugf("Install output: %s", stdout)
	}

	// Fix any missing dependencies (best effort)
	if !isRHEL {
		logger.Log.Debug("Fixing any missing dependencies...")
		conn.RunCommand("apt-get install -f -y 2>&1 || true")
	}

	// Clean up extracted directory and tar file
	conn.RunCommand(fmt.Sprintf("rm -rf /tmp/%s %s", packageDir, remotePackagePath))

	logger.Log.Info("✓ Packages installed")
	return nil
}
