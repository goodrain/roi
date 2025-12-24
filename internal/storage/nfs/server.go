package nfs

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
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

		logger.Log.Info("NFS server is running but share path not fully configured, updating configuration...")
	}

	// Step 1: Check if NFS packages are installed (skip automatic installation)
	logger.Log.Info("Checking NFS packages...")

	// TODO: Automatic package installation is disabled
	// Users need to manually install: nfs-utils/nfs-kernel-server, rpcbind
	// Uncomment the code below when automatic installation is ready

	// Detect OS type
	// osID, _, _ := conn.RunCommand("cat /etc/os-release | grep '^ID=' | cut -d'=' -f2 | tr -d '\"'")
	// osID = strings.TrimSpace(osID)
	// var isRHEL bool
	// var packageFile string
	// var packageDir string
	// if osID == "centos" || osID == "rhel" || osID == "rocky" || osID == "almalinux" || osID == "anolis" || osID == "alinux" || osID == "alios" || osID == "fedora" {
	// 	isRHEL = true
	// 	packageFile = "centos-nfs-lvm-packages.tar.gz"
	// 	packageDir = "centos-nfs-lvm-packages"
	// 	logger.Log.Info("Detected RHEL-based system")
	// } else {
	// 	isRHEL = false
	// 	packageFile = "ubuntu-nfs-lvm-packages.tar.gz"
	// 	packageDir = "ubuntu-nfs-lvm-packages"
	// 	logger.Log.Info("Detected Ubuntu system")
	// }
	// logger.Log.Info("Installing NFS server packages...")
	// if err := installNFSPackages(conn, isRHEL, packageFile, packageDir); err != nil {
	// 	return fmt.Errorf("failed to install NFS packages: %w", err)
	// }
	// logger.Log.Info("✓ NFS server packages installed")

	logger.Log.Warn("⚠️ Please ensure NFS packages are manually installed:")
	logger.Log.Warn("    - CentOS/RHEL: yum install -y nfs-utils")
	logger.Log.Warn("    - Ubuntu: apt install -y nfs-kernel-server nfs-common rpcbind")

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

// detectOSInfo 检测目标服务器的操作系统信息
// 返回：osType ("ubuntu" 或 "centos"), osVersion ("22.04", "24.04", "stream-8", "stream-9"), arch ("amd64" 或 "arm64")
func detectOSInfo(conn scope.SSHConnection) (osType, osVersion, arch string, err error) {
	// 检测架构
	archOutput, _, err := conn.RunCommand("uname -m")
	if err != nil {
		return "", "", "", fmt.Errorf("failed to detect architecture: %w", err)
	}
	archOutput = strings.TrimSpace(archOutput)

	// 标准化架构名称
	switch archOutput {
	case "x86_64", "amd64":
		arch = "amd64"
	case "aarch64", "arm64":
		arch = "arm64"
	default:
		return "", "", "", fmt.Errorf("unsupported architecture: %s (only amd64 and arm64 are supported)", archOutput)
	}

	// 检测操作系统
	osIDOutput, _, _ := conn.RunCommand("cat /etc/os-release | grep '^ID=' | cut -d'=' -f2 | tr -d '\"'")
	osID := strings.TrimSpace(osIDOutput)

	versionIDOutput, _, _ := conn.RunCommand("cat /etc/os-release | grep '^VERSION_ID=' | cut -d'=' -f2 | tr -d '\"'")
	versionID := strings.TrimSpace(versionIDOutput)

	// 判断操作系统类型和版本
	if osID == "ubuntu" {
		osType = "ubuntu"
		osVersion = versionID // "22.04" or "24.04"
	} else if osID == "centos" {
		osType = "centos"
		// 对于 CentOS Stream，需要特殊处理
		// CentOS Stream 8: VERSION_ID="8"
		// CentOS Stream 9: VERSION_ID="9"
		if versionID == "8" || versionID == "9" {
			osVersion = fmt.Sprintf("stream-%s", versionID)
		} else {
			return "", "", "", fmt.Errorf("unsupported CentOS version: %s (only CentOS Stream 8 and 9 are supported)", versionID)
		}
	} else {
		return "", "", "", fmt.Errorf("unsupported OS: %s (only Ubuntu and CentOS are supported)", osID)
	}

	return osType, osVersion, arch, nil
}

// installNFSPackages uploads and installs NFS packages from local tar.gz archive
func installNFSPackages(conn scope.SSHConnection, isRHEL bool, packageFile, packageDir string) error {
	// 1. 检测目标服务器的操作系统信息
	osType, osVersion, arch, err := detectOSInfo(conn)
	if err != nil {
		return fmt.Errorf("failed to detect OS info: %w", err)
	}

	logger.Log.Infof("Detected OS: %s %s (%s)", osType, osVersion, arch)

	// 2. 检查操作系统版本是否支持
	if !packages.IsOSVersionSupported(osType, osVersion) {
		return fmt.Errorf("❌ Unsupported OS version: %s %s\n\n"+
			"Supported versions:\n"+
			"  - Ubuntu: 22.04, 24.04\n"+
			"  - CentOS Stream: 8, 9\n\n"+
			"NFS/LVM packages are OS-version specific and must match exactly.\n"+
			"Please manually install nfs-utils, rpcbind, lvm2, and xfsprogs on this system,\n"+
			"or use a supported OS version.\n",
			osType, osVersion)
	}

	// 3. Check if packages are already installed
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

	// 4. 获取对应的包 URL 和本地路径
	downloadURL, localPath := packages.GetNFSLVMPackageURL(osType, osVersion, arch)
	localPackagePath := fmt.Sprintf("./offline-packages/%s", localPath)

	logger.Log.Infof("Using package: %s", localPath)

	// 5. 检查本地包是否存在
	// 这里简单检查文件是否存在，实际上在 Upload 时如果文件不存在会报错
	// 可以考虑先检查文件，给出更友好的提示

	// 确定远程包文件名（从 localPath 中提取文件名）
	parts := strings.Split(localPath, "/")
	remoteFileName := parts[len(parts)-1]
	remotePackagePath := fmt.Sprintf("/tmp/%s", remoteFileName)

	// 确定解压后的目录名（去掉 .tar.gz 后缀）
	remoteDirName := strings.TrimSuffix(remoteFileName, ".tar.gz")

	// 6. Upload package file to remote host
	logger.Log.Infof("Uploading package %s to remote host...", remoteFileName)
	if err := conn.Upload(localPackagePath, remotePackagePath); err != nil {
		// 提供更详细的错误信息，包括如何手动下载
		return fmt.Errorf("failed to upload package: %w\n\n"+
			"Package not found locally. Please download it first:\n"+
			"  wget %s -O %s\n", err, downloadURL, localPackagePath)
	}
	logger.Log.Info("✓ Package uploaded")

	// 7. Extract package in /tmp
	logger.Log.Info("Extracting packages...")
	extractCmd := fmt.Sprintf("cd /tmp && tar -xzf %s", remoteFileName)
	_, stderr, err := conn.RunCommand(extractCmd)
	if err != nil {
		return fmt.Errorf("failed to extract package: %s", stderr)
	}
	logger.Log.Info("✓ Packages extracted")

	// 8. Install packages
	logger.Log.Info("Installing packages...")
	var installCmd string
	if isRHEL {
		// For CentOS/RHEL: use yum localinstall to handle dependencies
		// First try yum localinstall (better dependency handling)
		installCmd = fmt.Sprintf("cd /tmp/%s && yum localinstall -y *.rpm 2>&1", remoteDirName)
	} else {
		// For Ubuntu: use dpkg to install all .deb files
		installCmd = fmt.Sprintf("cd /tmp/%s && dpkg -i *.deb 2>&1", remoteDirName)
	}

	stdout, stderr, err := conn.RunCommand(installCmd)
	logger.Log.Infof("Install output:\n%s", stdout)
	if err != nil && stderr != "" {
		logger.Log.Warnf("Package installation stderr: %s", stderr)

		// If yum failed, try rpm with nodeps as fallback
		if isRHEL {
			logger.Log.Info("Retrying with rpm --nodeps...")
			installCmd = fmt.Sprintf("cd /tmp/%s && rpm -Uvh --replacepkgs --nodeps *.rpm 2>&1", remoteDirName)
			stdout, _, _ = conn.RunCommand(installCmd)
			logger.Log.Infof("Retry output:\n%s", stdout)
		}
	}

	// 9. Fix any missing dependencies (best effort)
	if !isRHEL {
		logger.Log.Debug("Fixing any missing dependencies...")
		conn.RunCommand("apt-get install -f -y 2>&1 || true")
	}

	// 10. Verify installation
	logger.Log.Info("Verifying installation...")
	if isRHEL {
		verifyCmd := "command -v mount.nfs && rpm -q nfs-utils"
		stdout, _, err := conn.RunCommand(verifyCmd)
		if err != nil || stdout == "" {
			return fmt.Errorf("NFS client installation verification failed: mount.nfs command not found")
		}
	} else {
		verifyCmd := "command -v mount.nfs && dpkg -l nfs-common | grep '^ii'"
		stdout, _, err := conn.RunCommand(verifyCmd)
		if err != nil || stdout == "" {
			return fmt.Errorf("NFS client installation verification failed: mount.nfs command not found")
		}
	}

	// 11. Clean up extracted directory and tar file
	conn.RunCommand(fmt.Sprintf("rm -rf /tmp/%s %s", remoteDirName, remotePackagePath))

	logger.Log.Info("✓ Packages installed and verified")
	return nil
}
