package rke2

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/rainbond/rainbond-offline-installer/internal/rke2/diagnostics"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
)

// Installer manages RKE2 installation
type Installer struct {
	calicoVersion             string
	version                   string
	rainbondVersion           string
	token                     string
	serverConfig              *ServerConfig
	registryConfig            *RegistryConfig
	mirrorBaseURL             string
	packageMode               string
	multiArch                 bool
	offlinePackagesDir        string
	artifactsDir              string
	onlineBootstrapDir        string
	allowDeferredSystemAddons bool
}

var waitForAgentServiceReadyStep = WaitForAgentServiceReady

// NewInstaller creates a new RKE2 installer
func NewInstaller(rke2Version, token string) *Installer {
	return NewInstallerWithMirror(rke2Version, token, "")
}

// NewInstallerWithMirror creates a new RKE2 installer with custom mirror
func NewInstallerWithMirror(rke2Version, token, mirrorBaseURL string) *Installer {
	if rke2Version == "" {
		rke2Version = version.DefaultRKE2Version
	}
	if token == "" {
		token = RKE2DefaultToken
	}
	if mirrorBaseURL == "" {
		mirrorBaseURL = RKE2BinaryURLOfficial // Default to official
	}

	return &Installer{
		version:            rke2Version,
		rainbondVersion:    version.RainbondVersion,
		token:              token,
		serverConfig:       NewDefaultServerConfig(token),
		registryConfig:     NewDefaultRegistryConfig(), // Set default registry config for Rainbond
		mirrorBaseURL:      mirrorBaseURL,
		packageMode:        "offline",
		offlinePackagesDir: "./offline-packages",
		artifactsDir:       "/tmp/rke2-artifacts",
		onlineBootstrapDir: "./offline-packages",
	}
}

// SetServerConfig sets custom server configuration
func (i *Installer) SetServerConfig(cfg *ServerConfig) {
	i.serverConfig = cfg
}

// SetRegistryConfig sets private registry configuration
func (i *Installer) SetRegistryConfig(cfg *RegistryConfig) {
	i.registryConfig = cfg
}

func (i *Installer) SetPackageMode(mode string) {
	mode = strings.TrimSpace(strings.ToLower(mode))
	if mode == "" {
		return
	}
	i.packageMode = mode
}

func (i *Installer) SetRainbondVersion(ver string) {
	ver = strings.TrimSpace(ver)
	if ver == "" {
		return
	}
	i.rainbondVersion = ver
}

// SetMultiArch enables heterogeneous amd64 and arm64 node installation.
func (i *Installer) SetMultiArch(enabled bool) {
	i.multiArch = enabled
}

func (i *Installer) SetOnlineBootstrapDir(dir string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return
	}
	i.onlineBootstrapDir = dir
}

func (i *Installer) SetAllowDeferredSystemAddons(allow bool) {
	i.allowDeferredSystemAddons = allow
}

func (i *Installer) usesOfflineArtifacts() bool {
	return i.packageMode != "online"
}

// PrepareLocal prepares RKE2 offline artifacts from local package directory
func (i *Installer) PrepareLocal() error {
	logger.Log.Info("Preparing RKE2 offline artifacts from local packages...")

	arch := detectLocalArch()
	artifacts := i.requiredOfflineArtifacts(arch)
	offlinePackagesDir := i.offlinePackagesDir
	artifactsDir := i.artifactsDir

	allFound := true
	var missingFiles []string

	for _, artifact := range artifacts {
		offlinePath := filepath.Join(offlinePackagesDir, artifact)
		if _, err := os.Stat(offlinePath); os.IsNotExist(err) {
			allFound = false
			missingFiles = append(missingFiles, artifact)
		}
	}

	if !allFound {
		logger.Log.Errorf("Required RKE2 offline packages not found in %s:", offlinePackagesDir)
		for _, file := range missingFiles {
			logger.Log.Errorf("  - %s", file)
		}
		logger.Log.Error("")
		logger.Log.Error("Please download offline packages first by running:")
		logger.Log.Error("  roi download")
		logger.Log.Error("")
		return fmt.Errorf("missing required offline packages")
	}

	// Create temporary artifacts directory
	if err := os.MkdirAll(artifactsDir, 0755); err != nil {
		return fmt.Errorf("failed to create artifacts directory: %w", err)
	}

	// Copy artifacts from offline-packages to temp directory
	logger.Log.Info("Copying RKE2 artifacts from offline packages...")
	for _, artifact := range artifacts {
		srcPath := filepath.Join(offlinePackagesDir, artifact)
		dstPath := filepath.Join(artifactsDir, artifact)

		// Check if already copied
		if _, err := os.Stat(dstPath); err == nil {
			logger.Log.Infof("✓ Already prepared: %s", artifact)
			continue
		}

		logger.Log.Infof("Copying %s...", artifact)
		if err := copyFile(srcPath, dstPath); err != nil {
			return fmt.Errorf("failed to copy %s: %w", artifact, err)
		}

		// Make install.sh executable
		if artifact == "install.sh" {
			os.Chmod(dstPath, 0755)
		}

		logger.Log.Infof("✓ Copied: %s", artifact)
	}

	if i.multiArch {
		logger.Log.Info("✓ All RKE2 and Rainbond artifacts prepared successfully")
		return nil
	}

	// Download checksum file (it's small and needed for verification)
	checksumFileName := fmt.Sprintf("sha256sum-%s.txt", arch)
	checksumPath := filepath.Join(artifactsDir, checksumFileName)

	// Check if checksum file exists in offline packages
	offlineChecksumPath := filepath.Join(offlinePackagesDir, checksumFileName)
	if _, err := os.Stat(offlineChecksumPath); err == nil {
		// Copy from offline packages
		logger.Log.Infof("Copying checksum file: %s", checksumFileName)
		if err := copyFile(offlineChecksumPath, checksumPath); err != nil {
			return fmt.Errorf("failed to copy checksum file: %w", err)
		}
	} else {
		// Download checksum file if not in offline packages (it's small)
		versionEncoded := strings.ReplaceAll(i.version, "+", "%2B")
		checksumURL := fmt.Sprintf("%s/%s/%s", i.mirrorBaseURL, versionEncoded, checksumFileName)
		logger.Log.Infof("Downloading checksum file: %s", checksumFileName)
		if err := downloadFile(checksumPath, checksumURL); err != nil {
			logger.Log.Warnf("Failed to download checksum file, skipping verification: %v", err)
			// Continue without checksum verification
			return nil
		}
	}

	logger.Log.Info("✓ All RKE2 and Rainbond artifacts prepared successfully")
	return nil
}

func (i *Installer) requiredOfflineArtifacts(arch string) []string {
	if i.multiArch {
		artifacts := []string{
			"install.sh",
			"rke2.linux-amd64.tar.gz",
			"sha256sum-amd64.txt",
			"rke2.linux-arm64.tar.gz",
			"sha256sum-arm64.txt",
			"rke2-images-multiarch.tar.zst",
		}
		if packages.CNIRequiresCalicoImages(i.serverConfig.CNI) {
			artifacts = append(artifacts, packages.CalicoImagePackageName("all"))
		}
		return append(artifacts,
			"rke2-runtime-bootstrap-amd64.tar.zst",
			"rke2-runtime-bootstrap-arm64.tar.zst",
			"rainbond-images-multiarch.tar.zst",
		)
	}

	artifacts := []string{
		fmt.Sprintf("rke2.linux-%s.tar.gz", arch),
		fmt.Sprintf("rke2-images.linux-%s.tar.zst", arch),
	}
	if packages.CNIRequiresCalicoImages(i.serverConfig.CNI) {
		artifacts = append(artifacts, packages.CalicoImagePackageName(arch))
	}
	return append(artifacts,
		fmt.Sprintf("rainbond-images-%s.tar.zst", arch),
		"install.sh",
	)
}

// copyFile copies a file from src to dst
func copyFile(src, dst string) error {
	sourceFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sourceFile.Close()

	destFile, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer destFile.Close()

	_, err = io.Copy(destFile, sourceFile)
	if err != nil {
		return err
	}

	return destFile.Sync()
}

// downloadFile downloads a file from URL to local path with progress bar and resume support
func downloadFile(localPath, url string) error {
	tmpPath := localPath + ".tmp"

	// Check if partial download exists
	var existingSize int64 = 0
	if stat, err := os.Stat(tmpPath); err == nil {
		existingSize = stat.Size()
		logger.Log.Debugf("Found partial download: %d bytes", existingSize)
	}

	// Create HTTP request with Range header for resume
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return err
	}

	if existingSize > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", existingSize))
	}

	// Execute request
	client := &http.Client{
		Timeout: 30 * time.Minute, // Long timeout for large files
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	// Check status code
	// 200 = full content, 206 = partial content (resume)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, resp.Status)
	}

	// Get total size
	totalSize := resp.ContentLength + existingSize
	if resp.StatusCode == http.StatusOK {
		totalSize = resp.ContentLength
		existingSize = 0 // Full download, reset existing size
	}

	// Open file for writing (append if resume, create if new)
	var out *os.File
	if existingSize > 0 && resp.StatusCode == http.StatusPartialContent {
		out, err = os.OpenFile(tmpPath, os.O_APPEND|os.O_WRONLY, 0644)
		logger.Log.Debugf("Resuming download from %d bytes", existingSize)
	} else {
		out, err = os.Create(tmpPath)
	}
	if err != nil {
		return err
	}
	defer out.Close()

	// Create progress writer
	downloaded := existingSize
	lastPrint := time.Now()
	startTime := time.Now()
	lastDownloaded := downloaded
	hasProgress := false // Track if we've printed progress

	// Copy with progress tracking
	buffer := make([]byte, 32*1024) // 32KB buffer
	for {
		n, err := resp.Body.Read(buffer)
		if n > 0 {
			_, writeErr := out.Write(buffer[:n])
			if writeErr != nil {
				// Clear progress line on error
				if hasProgress {
					logger.Log.ProgressDone()
				}
				return writeErr
			}

			downloaded += int64(n)

			// Print progress every 500ms
			now := time.Now()
			if now.Sub(lastPrint) > 500*time.Millisecond {
				percentage := float64(downloaded) / float64(totalSize) * 100
				speed := float64(downloaded-lastDownloaded) / now.Sub(lastPrint).Seconds()
				speedMB := speed / 1024 / 1024

				// Estimate time remaining
				if speed > 0 {
					remaining := float64(totalSize-downloaded) / speed
					logger.Log.Progress("  Downloading: %.1f%% | %.1f MB/s | ETA: %s",
						percentage,
						speedMB,
						formatDuration(time.Duration(remaining)*time.Second))
				} else {
					logger.Log.Progress("  Downloading: %.1f%%", percentage)
				}

				hasProgress = true
				lastPrint = now
				lastDownloaded = downloaded
			}
		}

		if err == io.EOF {
			break
		}
		if err != nil {
			// Clear progress line on error
			if hasProgress {
				logger.Log.ProgressDone()
			}
			return err
		}
	}

	// Complete progress line and print summary
	if hasProgress {
		logger.Log.ProgressDone()
	}
	elapsed := time.Since(startTime)
	avgSpeed := float64(downloaded-existingSize) / elapsed.Seconds() / 1024 / 1024
	logger.Log.Infof("  Completed: %.1f MB in %s (avg: %.1f MB/s)",
		float64(totalSize)/1024/1024,
		formatDuration(elapsed),
		avgSpeed)

	// Move temp file to final location
	return os.Rename(tmpPath, localPath)
}

// formatDuration formats duration in human-readable format
func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	} else if d < time.Hour {
		return fmt.Sprintf("%dm%ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
}

// parseChecksumFile parses sha256sum file and returns a map of filename -> checksum
func parseChecksumFile(checksumPath string) (map[string]string, error) {
	file, err := os.Open(checksumPath)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	checksums := make(map[string]string)
	scanner := bufio.NewScanner(file)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		// Format: "checksum  filename" or "checksum filename"
		parts := strings.Fields(line)
		if len(parts) >= 2 {
			checksum := parts[0]
			filename := parts[1]
			checksums[filename] = checksum
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, err
	}

	return checksums, nil
}

// verifyChecksum verifies the SHA256 checksum of a file
func verifyChecksum(filePath string, expectedChecksum string) bool {
	if expectedChecksum == "" {
		logger.Log.Warnf("No checksum found for %s, skipping verification", filepath.Base(filePath))
		return true
	}

	file, err := os.Open(filePath)
	if err != nil {
		logger.Log.Errorf("Failed to open file for checksum: %v", err)
		return false
	}
	defer file.Close()

	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		logger.Log.Errorf("Failed to calculate checksum: %v", err)
		return false
	}

	actualChecksum := hex.EncodeToString(hash.Sum(nil))
	return actualChecksum == expectedChecksum
}

// isLocalHost checks if the given host address refers to the local machine
func isLocalHost(host string) bool {
	// Check common localhost addresses
	if host == "127.0.0.1" || host == "localhost" || strings.HasPrefix(host, "localhost:") {
		return true
	}

	// Check if host matches current system hostname
	currentHostname, err := os.Hostname()
	if err == nil && host == currentHostname {
		return true
	}

	return false
}

// InstallServer installs RKE2 server on the given host using rke2-install.sh script
func (i *Installer) InstallServer(conn Connection, isFirstServer bool, hostName, internalIP, externalIP string) error {
	logger.Log.Infof("[%s] Installing RKE2 server...", conn.GetHost())

	// Check if RKE2 is already installed
	if IsInstalled(conn) {
		installedVersion, err := GetVersion(conn)
		if err == nil && installedVersion != "" {
			logger.Log.Infof("[%s] RKE2 is already installed (%s)", conn.GetHost(), installedVersion)

			// Check if version matches
			if !strings.Contains(installedVersion, i.version) {
				return fmt.Errorf("RKE2 version mismatch: installed=%s, expected=%s. Please uninstall first using system tools",
					installedVersion, i.version)
			}

			// Check if server service is already running
			if IsServerRunning(conn) {
				if err := i.uploadBootstrapCalicoNodeAddressConfig(conn, isFirstServer); err != nil {
					return err
				}
				logger.Log.Infof("[%s] RKE2 server is already running, skipping installation", conn.GetHost())
				return nil
			}

			logger.Log.Infof("[%s] RKE2 installed but server not running, will start service", conn.GetHost())
		}
	}

	// Create directories
	if err := i.createDirectories(conn); err != nil {
		return err
	}

	// Generate and upload config BEFORE installation
	if err := i.uploadServerConfig(conn, isFirstServer, hostName, internalIP, externalIP); err != nil {
		return err
	}

	if err := i.uploadBootstrapCalicoNodeAddressConfig(conn, isFirstServer); err != nil {
		return err
	}

	// Upload Rainbond-specific config (always required for Rainbond)
	if err := i.uploadRainbondConfig(conn); err != nil {
		return err
	}

	// Upload registry config (always required for Rainbond)
	if err := i.uploadRegistryConfig(conn); err != nil {
		return err
	}

	// Install RKE2 using official rke2-install.sh script
	if err := i.installRKE2UsingScript(conn, "server", isFirstServer); err != nil {
		return err
	}

	// Wait for ready
	if isFirstServer {
		if err := i.waitServerReady(conn); err != nil {
			return err
		}
	}

	logger.Log.Infof("[%s] RKE2 server installed successfully", conn.GetHost())
	return nil
}

// uploadBootstrapCalicoNodeAddressConfig configures the cluster-scoped Calico
// HelmChartConfig from the bootstrap server only.
func (i *Installer) uploadBootstrapCalicoNodeAddressConfig(conn Connection, isBootstrapServer bool) error {
	if !isBootstrapServer {
		return nil
	}
	if i.calicoVersion != "" {
		return i.uploadCalicoVersionConfig(conn)
	}

	return i.uploadCalicoNodeAddressConfig(conn)
}

// uploadCalicoNodeAddressConfig configures Calico to use the Kubernetes
// NodeInternalIP when Calico is the selected RKE2 CNI. This avoids unreliable
// first-found interface selection on multi-homed nodes.
func (i *Installer) uploadCalicoNodeAddressConfig(conn Connection) error {
	if i.serverConfig == nil || !strings.EqualFold(strings.TrimSpace(i.serverConfig.CNI), "calico") {
		return nil
	}

	configContent := GenerateCalicoNodeAddressConfig()

	const tmpFile = "/tmp/rke2-calico-config.yaml"
	if err := conn.WriteFile(tmpFile, configContent, 0644); err != nil {
		return fmt.Errorf("failed to write Calico node address config: %w", err)
	}

	if _, _, err := conn.RunCommand(fmt.Sprintf("mv %s %s", tmpFile, RKE2CalicoConfigFile)); err != nil {
		return fmt.Errorf("failed to move Calico node address config: %w", err)
	}

	logger.Log.Infof("[%s] Calico NodeInternalIP autodetection configuration deployed", conn.GetHost())
	return nil
}

// InstallAgent installs RKE2 agent on the given host using rke2-install.sh script
func (i *Installer) InstallAgent(conn Connection, serverURL string, hostName, internalIP, externalIP string) error {
	logger.Log.Infof("[%s] Installing RKE2 agent...", conn.GetHost())

	if IsServerRunning(conn) {
		return fmt.Errorf("rke2-server is active on agent node %s; drain and delete the node from the cluster, then uninstall RKE2 before installing it as an agent", conn.GetHost())
	}

	// Check if RKE2 is already installed
	if IsInstalled(conn) {
		installedVersion, err := GetVersion(conn)
		if err == nil && installedVersion != "" {
			logger.Log.Infof("[%s] RKE2 is already installed (%s)", conn.GetHost(), installedVersion)

			// Check if version matches
			if !strings.Contains(installedVersion, i.version) {
				return fmt.Errorf("RKE2 version mismatch: installed=%s, expected=%s. Please uninstall first using system tools",
					installedVersion, i.version)
			}

			// Check if agent service is already running
			if IsAgentRunning(conn) {
				logger.Log.Infof("[%s] RKE2 agent is already running, skipping installation", conn.GetHost())
				if err := i.disableServerServiceOnAgent(conn); err != nil {
					return err
				}
				return nil
			}

			logger.Log.Infof("[%s] RKE2 installed but agent not running, will start service", conn.GetHost())
		}
	}

	// Create directories
	if err := i.createDirectories(conn); err != nil {
		return err
	}

	// Generate and upload agent config BEFORE installation
	if err := i.uploadAgentConfig(conn, serverURL, hostName, internalIP, externalIP); err != nil {
		return err
	}

	// Upload Rainbond-specific config (always required for Rainbond)
	if err := i.uploadRainbondConfig(conn); err != nil {
		return err
	}

	// Upload registry config (always required for Rainbond)
	if err := i.uploadRegistryConfig(conn); err != nil {
		return err
	}

	// Install RKE2 using official rke2-install.sh script
	if err := i.installRKE2UsingScript(conn, "agent", false); err != nil {
		return err
	}

	if err := i.disableServerServiceOnAgent(conn); err != nil {
		return err
	}

	// Treat the early agent-service probe as advisory. Slower nodes can still
	// join successfully during the later cluster-level readiness wait.
	if err := waitForAgentServiceReadyStep(conn, hostName, externalIP, 30); err != nil {
		logger.Log.Warnf("[%s] rke2-agent is still starting: %v", conn.GetHost(), err)
	}

	logger.Log.Infof("[%s] RKE2 agent installed successfully", conn.GetHost())
	return nil
}

func (i *Installer) disableServerServiceOnAgent(conn Connection) error {
	logger.Log.Infof("[%s] Disabling rke2-server service on agent node...", conn.GetHost())

	commands := []string{
		fmt.Sprintf("systemctl disable %s 2>/dev/null || true", RKE2ServerService),
		fmt.Sprintf("systemctl mask --force %s", RKE2ServerService),
		"systemctl daemon-reload",
	}
	for _, cmd := range commands {
		if _, _, err := conn.RunCommand(cmd); err != nil {
			return fmt.Errorf("failed to disable %s on agent node %s: %w", RKE2ServerService, conn.GetHost(), err)
		}
	}

	logger.Log.Infof("[%s] rke2-server service is masked on agent node", conn.GetHost())
	return nil
}

// createDirectories creates necessary directories on remote host
func (i *Installer) createDirectories(conn Connection) error {
	logger.Log.Debugf("[%s] Creating RKE2 directories...", conn.GetHost())

	dirs := []string{
		RKE2ConfigDir,
		RKE2DataDir,
		RKE2ManifestsDir,
		"/etc/rancher/rke2/config.yaml.d",
	}

	for _, dir := range dirs {
		cmd := fmt.Sprintf("mkdir -p %s", dir)
		if _, _, err := conn.RunCommand(cmd); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", dir, err)
		}
	}

	return nil
}

// installRKE2UsingScript installs RKE2 using online or offline assets.
// For localhost installations (single-node mode), it uses the local artifacts directly.
// For remote hosts, it uploads artifacts via SSH before installation.
func (i *Installer) installRKE2UsingScript(conn Connection, installType string, includeOfflineImages bool) error {
	if !i.usesOfflineArtifacts() {
		return i.installRKE2OnlineUsingScript(conn, installType, includeOfflineImages)
	}

	logger.Log.Infof("[%s] Installing RKE2 %s using offline artifacts...", conn.GetHost(), installType)

	// Unified artifacts directory (no version subdirectory)
	artifactsDir := i.artifactsDir

	// Use the connection mode instead of host string heuristics so the
	// bootstrap node can skip self-upload even when its inventory name is
	// not "localhost".
	host := conn.GetHost()
	isLocalhost := conn.IsLocal()
	arch := detectLocalArch()

	var artifactPath string
	if isLocalhost {
		// For localhost, use the local artifacts directory directly without upload
		logger.Log.Infof("[%s] Detected localhost installation, using local artifacts directly", host)
		artifactPath = artifactsDir
	} else {
		// For remote hosts, upload artifacts via SSH
		artifactPath = artifactsDir

		// Create remote artifacts directory
		if _, _, err := conn.RunCommand(fmt.Sprintf("mkdir -p %s", artifactPath)); err != nil {
			return fmt.Errorf("failed to create remote artifacts directory: %w", err)
		}

		// Detect remote host architecture
		detectedArch, err := detectRemoteArch(conn)
		if err != nil {
			return fmt.Errorf("failed to detect remote architecture: %w", err)
		}
		arch = detectedArch
		logger.Log.Infof("[%s] Detected architecture: %s", conn.GetHost(), arch)

		// Upload the core offline artifacts to every node, and reserve the large image bundles
		// for the first server. Later nodes can fetch images from the embedded mirror.
		artifacts := []string{
			fmt.Sprintf("rke2.linux-%s.tar.gz", arch),
			fmt.Sprintf("sha256sum-%s.txt", arch),
			"install.sh",
		}
		if includeOfflineImages && !i.multiArch {
			artifacts = append(artifacts,
				fmt.Sprintf("rke2-images.linux-%s.tar.zst", arch),
			)
			if packages.CNIRequiresCalicoImages(i.serverConfig.CNI) {
				artifacts = append(artifacts, packages.CalicoImagePackageName(arch))
			}
			artifacts = append(artifacts, fmt.Sprintf("rainbond-images-%s.tar.zst", arch))
		}

		for _, artifact := range artifacts {
			localPath := filepath.Join(artifactsDir, artifact)
			remotePath := filepath.Join(artifactPath, artifact)

			logger.Log.Infof("[%s] Uploading %s to %s...", conn.GetHost(), artifact, artifactPath)
			if err := conn.Upload(localPath, remotePath); err != nil {
				return fmt.Errorf("failed to upload %s to %s: %w", artifact, artifactPath, err)
			}
		}

		// Make install.sh executable
		if _, _, err := conn.RunCommand(fmt.Sprintf("chmod +x %s/install.sh", artifactPath)); err != nil {
			return fmt.Errorf("failed to chmod install.sh: %w", err)
		}
	}

	if includeOfflineImages && i.multiArch {
		if err := i.stageOfflineBootstrapImages(conn, arch); err != nil {
			return err
		}
	}

	// Run install.sh with INSTALL_RKE2_ARTIFACT_PATH
	installCmd := fmt.Sprintf(
		"INSTALL_RKE2_ARTIFACT_PATH=%s INSTALL_RKE2_METHOD='tar' INSTALL_RKE2_TYPE='%s' sh %s/install.sh",
		artifactPath,
		installType,
		artifactPath,
	)

	logger.Log.Infof("[%s] Running offline installation: %s", conn.GetHost(), installCmd)

	stdout, stderr, err := conn.RunCommand(installCmd)

	// Show installation output in debug mode
	if stdout != "" {
		logger.Log.Debugf("[%s] Install stdout:\n%s", conn.GetHost(), stdout)
	}
	if stderr != "" {
		logger.Log.Debugf("[%s] Install stderr:\n%s", conn.GetHost(), stderr)
	}

	if err != nil {
		// Show output on error
		if stdout != "" {
			logger.Log.Errorf("[%s] Install stdout:\n%s", conn.GetHost(), stdout)
		}
		if stderr != "" {
			logger.Log.Errorf("[%s] Install stderr:\n%s", conn.GetHost(), stderr)
		}
		ctx := diagnostics.Context{
			Role:      roleForInstallType(installType),
			Host:      conn.GetHost(),
			StepTitle: fmt.Sprintf("Install RKE2 %s", installType),
		}
		diag := i.buildFailureDiagnosis(conn, diagnostics.StageInstallScript, ctx, serviceNameForInstallType(installType), stdout, stderr)
		fmt.Println(diagnostics.RenderFailureSummary(ctx, diag))
		return diagnostics.Wrap(fmt.Errorf("failed to install RKE2 %s: %w", installType, err), diagnostics.StageInstallScript, ctx, diag)
	}

	// Enable and start service
	serviceName := RKE2ServerService
	if installType == "agent" {
		serviceName = RKE2AgentService
	}

	logger.Log.Infof("[%s] Starting %s service...", conn.GetHost(), serviceName)
	startCmd := fmt.Sprintf("systemctl unmask %s && systemctl enable %s && systemctl start --no-block %s", serviceName, serviceName, serviceName)
	startStdout, startStderr, err := conn.RunCommand(startCmd)
	if err != nil {
		ctx := diagnostics.Context{
			Role:      roleForInstallType(installType),
			Host:      conn.GetHost(),
			StepTitle: fmt.Sprintf("Start RKE2 %s service", installType),
		}
		diag := i.buildFailureDiagnosis(conn, diagnostics.StageStartService, ctx, serviceName, startStdout, startStderr)
		fmt.Println(diagnostics.RenderFailureSummary(ctx, diag))
		return diagnostics.Wrap(fmt.Errorf("failed to start %s service: %w", serviceName, err), diagnostics.StageStartService, ctx, diag)
	}

	logger.Log.Infof("[%s] RKE2 %s installed and started", conn.GetHost(), installType)
	return nil
}

func (i *Installer) stageOfflineBootstrapImages(conn Connection, arch string) error {
	if _, _, err := conn.RunCommand(fmt.Sprintf("mkdir -p %s", RKE2AgentImagesDir)); err != nil {
		return fmt.Errorf("failed to create offline bootstrap image directory: %w", err)
	}

	images := []string{
		"rke2-images-multiarch.tar.zst",
	}
	if packages.CNIRequiresCalicoImages(i.serverConfig.CNI) {
		images = append(images, packages.CalicoImagePackageName("all"))
	}
	images = append(images, bootstrapRuntimeArchive(arch), "rainbond-images-multiarch.tar.zst")
	for _, name := range images {
		localPath := filepath.Join(i.artifactsDir, name)
		remotePath := filepath.Join(RKE2AgentImagesDir, name)
		logger.Log.Infof("[%s] Staging offline bootstrap image %s to %s", conn.GetHost(), name, remotePath)
		if conn.IsLocal() {
			if _, _, err := conn.RunCommand(fmt.Sprintf("cp %s %s", localPath, remotePath)); err != nil {
				return fmt.Errorf("failed to stage offline bootstrap image %s locally: %w", name, err)
			}
			continue
		}

		if err := conn.Upload(localPath, remotePath); err != nil {
			return fmt.Errorf("failed to upload offline bootstrap image %s: %w", name, err)
		}
	}

	return nil
}

func (i *Installer) installRKE2OnlineUsingScript(conn Connection, installType string, includeBootstrapImages bool) error {
	logger.Log.Infof("[%s] Installing RKE2 %s using online resources...", conn.GetHost(), installType)

	if includeBootstrapImages {
		if err := i.stageOnlineBootstrapImages(conn); err != nil {
			return err
		}
	}

	installCmd := i.buildOnlineInstallCommand(installType)
	logger.Log.Infof("[%s] Running online installation: %s", conn.GetHost(), i.buildOnlineInstallSummary(installType))
	logger.Log.Debugf("[%s] Online install command: %s", conn.GetHost(), installCmd)

	stdout, stderr, err := conn.RunCommand(installCmd)

	if stdout != "" {
		logger.Log.Debugf("[%s] Install stdout:\n%s", conn.GetHost(), stdout)
	}
	if stderr != "" {
		logger.Log.Debugf("[%s] Install stderr:\n%s", conn.GetHost(), stderr)
	}

	if err != nil {
		if stdout != "" {
			logger.Log.Errorf("[%s] Install stdout:\n%s", conn.GetHost(), stdout)
		}
		if stderr != "" {
			logger.Log.Errorf("[%s] Install stderr:\n%s", conn.GetHost(), stderr)
		}
		ctx := diagnostics.Context{
			Role:      roleForInstallType(installType),
			Host:      conn.GetHost(),
			StepTitle: fmt.Sprintf("Install RKE2 %s", installType),
		}
		diag := i.buildFailureDiagnosis(conn, diagnostics.StageInstallScript, ctx, serviceNameForInstallType(installType), stdout, stderr)
		fmt.Println(diagnostics.RenderFailureSummary(ctx, diag))
		return diagnostics.Wrap(fmt.Errorf("failed to install RKE2 %s: %w", installType, err), diagnostics.StageInstallScript, ctx, diag)
	}

	serviceName := RKE2ServerService
	if installType == "agent" {
		serviceName = RKE2AgentService
	}

	logger.Log.Infof("[%s] Starting %s service...", conn.GetHost(), serviceName)
	startCmd := fmt.Sprintf("systemctl unmask %s && systemctl enable %s && systemctl start --no-block %s", serviceName, serviceName, serviceName)
	startStdout, startStderr, err := conn.RunCommand(startCmd)
	if err != nil {
		ctx := diagnostics.Context{
			Role:      roleForInstallType(installType),
			Host:      conn.GetHost(),
			StepTitle: fmt.Sprintf("Start RKE2 %s service", installType),
		}
		diag := i.buildFailureDiagnosis(conn, diagnostics.StageStartService, ctx, serviceName, startStdout, startStderr)
		fmt.Println(diagnostics.RenderFailureSummary(ctx, diag))
		return diagnostics.Wrap(fmt.Errorf("failed to start %s service: %w", serviceName, err), diagnostics.StageStartService, ctx, diag)
	}

	logger.Log.Infof("[%s] RKE2 %s installed and started", conn.GetHost(), installType)
	return nil
}

func (i *Installer) stageOnlineBootstrapImages(conn Connection) error {
	if _, _, err := conn.RunCommand(fmt.Sprintf("mkdir -p %s", RKE2AgentImagesDir)); err != nil {
		return fmt.Errorf("failed to create online bootstrap image directory: %w", err)
	}

	arch := detectLocalArch()
	if !conn.IsLocal() {
		detectedArch, err := detectRemoteArch(conn)
		if err != nil {
			return fmt.Errorf("failed to detect remote architecture for online bootstrap images: %w", err)
		}
		arch = detectedArch
	}

	imagePkgs, err := selectOnlineBootstrapImagePackages(i.version, i.rainbondVersion, arch, i.serverConfig.CNI, i.multiArch)
	if err != nil {
		return err
	}

	for _, imagePkg := range imagePkgs {
		localPath := filepath.Join(i.onlineBootstrapDir, imagePkg.Name)
		if _, err := os.Stat(localPath); err != nil {
			return fmt.Errorf("online bootstrap image %s not found in %s: %w", imagePkg.Name, i.onlineBootstrapDir, err)
		}

		remotePath := filepath.Join(RKE2AgentImagesDir, imagePkg.Name)
		logger.Log.Infof("[%s] Staging online bootstrap image %s to %s", conn.GetHost(), imagePkg.Name, remotePath)
		if conn.IsLocal() {
			cmd := fmt.Sprintf("cp %s %s", localPath, remotePath)
			if _, _, err := conn.RunCommand(cmd); err != nil {
				return fmt.Errorf("failed to stage online bootstrap image %s locally: %w", imagePkg.Name, err)
			}
			continue
		}

		if err := conn.Upload(localPath, remotePath); err != nil {
			return fmt.Errorf("failed to upload online bootstrap image %s: %w", imagePkg.Name, err)
		}
	}

	return nil
}

func (i *Installer) buildOnlineInstallCommand(installType string) string {
	installScriptURL := RKE2InstallScriptOfficial
	if i.mirrorBaseURL == RKE2BinaryURLCN {
		installScriptURL = RKE2InstallScriptCN
	}

	return fmt.Sprintf(
		"if command -v curl >/dev/null 2>&1; then curl -sfL %s -o /tmp/rke2-install.sh; elif command -v wget >/dev/null 2>&1; then wget -qO /tmp/rke2-install.sh %s; else echo 'curl or wget is required to install RKE2 online' >&2; exit 1; fi && chmod +x /tmp/rke2-install.sh && INSTALL_RKE2_METHOD='tar' INSTALL_RKE2_TYPE='%s' INSTALL_RKE2_VERSION='%s' INSTALL_RKE2_ARTIFACT_URL='%s' sh /tmp/rke2-install.sh",
		installScriptURL,
		installScriptURL,
		installType,
		i.version,
		i.mirrorBaseURL,
	)
}

func (i *Installer) buildOnlineInstallSummary(installType string) string {
	return fmt.Sprintf("type=%s, version=%s, artifact_url=%s", installType, i.version, i.mirrorBaseURL)
}

// uploadServerConfig uploads server configuration
func (i *Installer) uploadServerConfig(conn Connection, isFirstServer bool, hostName, internalIP, externalIP string) error {
	logger.Log.Debugf("[%s] Uploading server configuration...", conn.GetHost())

	serverConfig := *i.serverConfig
	if i.multiArch && isFirstServer {
		arch, err := detectRemoteArch(conn)
		if err != nil {
			return fmt.Errorf("failed to detect bootstrap architecture for runtime image: %w", err)
		}
		serverConfig.RuntimeImage = bootstrapRuntimeImage(i.version, arch)
	}

	// Set node configuration
	serverConfig.NodeName = hostName
	serverConfig.NodeIP = internalIP
	// Only set node-external-ip if it's different from node-ip
	if externalIP != "" && externalIP != internalIP {
		serverConfig.NodeExternalIP = externalIP
	} else {
		serverConfig.NodeExternalIP = ""
	}

	configContent, err := GenerateServerConfig(&serverConfig)
	if err != nil {
		return fmt.Errorf("failed to generate config: %w", err)
	}

	// Print config content in debug mode
	if logger.Log.IsDebug() {
		logger.Log.Debugf("[%s] === RKE2 Server Config (%s) ===", conn.GetHost(), RKE2ConfigFile)
		logger.Log.Debug(configContent)
		logger.Log.Debug("=====================================")
	}

	// Write config to temporary file
	tmpFile := "/tmp/rke2-server-config.yaml"
	if err := conn.WriteFile(tmpFile, configContent, 0644); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}

	// Move to final location
	cmd := fmt.Sprintf("mv %s %s", tmpFile, RKE2ConfigFile)
	if _, _, err := conn.RunCommand(cmd); err != nil {
		return fmt.Errorf("failed to move config file: %w", err)
	}

	logger.Log.Debugf("[%s] Configuration uploaded", conn.GetHost())
	return nil
}

// uploadAgentConfig uploads agent configuration
func (i *Installer) uploadAgentConfig(conn Connection, serverURL string, hostName, internalIP, externalIP string) error {
	logger.Log.Debugf("[%s] Uploading agent configuration...", conn.GetHost())

	agentConfig := NewDefaultAgentConfig(serverURL, i.token)

	// Set node configuration
	agentConfig.NodeName = hostName
	agentConfig.NodeIP = internalIP
	// Only set node-external-ip if it's different from node-ip
	if externalIP != "" && externalIP != internalIP {
		agentConfig.NodeExternalIP = externalIP
	} else {
		agentConfig.NodeExternalIP = ""
	}

	configContent, err := GenerateAgentConfig(agentConfig)
	if err != nil {
		return fmt.Errorf("failed to generate config: %w", err)
	}

	// Print config content in debug mode
	if logger.Log.IsDebug() {
		logger.Log.Debugf("[%s] === RKE2 Agent Config (%s) ===", conn.GetHost(), RKE2ConfigFile)
		logger.Log.Debug(configContent)
		logger.Log.Debug("====================================")
	}

	// Write config to temporary file
	tmpFile := "/tmp/rke2-agent-config.yaml"
	if err := conn.WriteFile(tmpFile, configContent, 0644); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}

	// Move to final location
	cmd := fmt.Sprintf("mv %s %s", tmpFile, RKE2ConfigFile)
	if _, _, err := conn.RunCommand(cmd); err != nil {
		return fmt.Errorf("failed to move config file: %w", err)
	}

	logger.Log.Debugf("[%s] Configuration uploaded", conn.GetHost())
	return nil
}

// uploadRegistryConfig uploads private registry configuration
func (i *Installer) uploadRegistryConfig(conn Connection) error {
	logger.Log.Debugf("[%s] Uploading registry configuration...", conn.GetHost())

	// Use default config if not set
	registryConfig := i.registryConfig
	if registryConfig == nil {
		registryConfig = NewDefaultRegistryConfig()
	}

	configContent, err := GenerateRegistryConfig(registryConfig)
	if err != nil {
		return fmt.Errorf("failed to generate registry config: %w", err)
	}

	registryConfigFile := filepath.Join(RKE2ConfigDir, "registries.yaml")

	// Print config content in debug mode
	if logger.Log.IsDebug() {
		logger.Log.Debugf("[%s] === RKE2 Registry Config (%s) ===", conn.GetHost(), registryConfigFile)
		logger.Log.Debug(configContent)
		logger.Log.Debug("==========================================")
	}

	// Write config to temporary file
	tmpFile := "/tmp/rke2-registries.yaml"
	if err := conn.WriteFile(tmpFile, configContent, 0644); err != nil {
		return fmt.Errorf("failed to write registry config file: %w", err)
	}

	// Move to final location
	cmd := fmt.Sprintf("mv %s %s", tmpFile, registryConfigFile)
	if _, _, err := conn.RunCommand(cmd); err != nil {
		return fmt.Errorf("failed to move registry config file: %w", err)
	}

	logger.Log.Infof("[%s] ✓ Registry configuration deployed: goodrain.me, docker.io, registry.cn-hangzhou.aliyuncs.com", conn.GetHost())
	return nil
}

// uploadRainbondConfig uploads Rainbond-specific RKE2 configuration
func (i *Installer) uploadRainbondConfig(conn Connection) error {
	logger.Log.Debugf("[%s] Uploading Rainbond configuration...", conn.GetHost())

	configContent, err := GenerateRainbondConfig()
	if err != nil {
		return fmt.Errorf("failed to generate rainbond config: %w", err)
	}

	// Print config content in debug mode
	if logger.Log.IsDebug() {
		logger.Log.Debugf("[%s] === RKE2 Rainbond Config (%s) ===", conn.GetHost(), RKE2RainbondConfigFile)
		logger.Log.Debug(configContent)
		logger.Log.Debug("================================================")
	}

	// Write config to temporary file
	tmpFile := "/tmp/rke2-00-rbd.yaml"
	if err := conn.WriteFile(tmpFile, configContent, 0644); err != nil {
		return fmt.Errorf("failed to write rainbond config file: %w", err)
	}

	// Move to final location
	cmd := fmt.Sprintf("mv %s %s", tmpFile, RKE2RainbondConfigFile)
	if _, _, err := conn.RunCommand(cmd); err != nil {
		return fmt.Errorf("failed to move rainbond config file: %w", err)
	}

	logger.Log.Infof("[%s] ✓ Rainbond configuration deployed: disabled rke2-ingress-nginx, max pods 250", conn.GetHost())
	return nil
}

// waitServerReady waits for RKE2 server to be ready
func (i *Installer) waitServerReady(conn Connection) error {
	ctx := diagnostics.Context{
		Operation: diagnostics.OperationUp,
		Role:      diagnostics.RoleServer,
		Host:      conn.GetHost(),
		StepTitle: "Install first server",
	}
	return i.waitServerReadyWithReporter(conn, ctx, RKE2ReadyTimeout, 10*time.Second, func(msg string) {
		fmt.Println(msg)
	})
}

func (i *Installer) waitServerReadyWithReporter(conn Connection, ctx diagnostics.Context, timeout, interval time.Duration, report func(string)) error {
	if report == nil {
		report = func(string) {}
	}

	progress := diagnostics.NewStepProgressReporter(ctx, report)
	start := time.Now()
	deadline := start.Add(timeout)

	for time.Now().Before(deadline) {
		snap, _ := diagnostics.CollectServerSnapshot(conn, ctx)
		stage := determineServerWaitStage(snap)

		if stage == diagnostics.StageWaitKubeSystemPods && snap.KubeSystemTotalPods > 0 &&
			(snap.KubeSystemReadyPods >= snap.KubeSystemTotalPods ||
				(i.allowDeferredSystemAddons && hasOnlyDeferredSystemAddonsPending(snap))) {
			progress.Success("RKE2 server is ready")
			return nil
		}

		progress.Advance(stage, snap)

		time.Sleep(interval)
	}

	snap, _ := diagnostics.CollectServerSnapshot(conn, ctx)
	stage := determineServerWaitStage(snap)
	diag := diagnostics.ClassifyFailure(stage, ctx, snap)
	diag.DetailCommands = diagnostics.BuildDetailCommands(ctx, RKE2ServerService)
	report(diagnostics.RenderFailureSummary(ctx, diag))
	return diagnostics.Wrap(fmt.Errorf("timeout waiting for server to be ready"), stage, ctx, diag)
}

func determineServerWaitStage(snap diagnostics.ProbeSnapshot) diagnostics.Stage {
	if !snap.ServiceActive {
		return diagnostics.StageWaitServiceActive
	}
	if !snap.KubectlOK || !snap.Port6443Listening {
		return diagnostics.StageWaitAPIReady
	}
	return diagnostics.StageWaitKubeSystemPods
}

func hasOnlyDeferredSystemAddonsPending(snap diagnostics.ProbeSnapshot) bool {
	if len(snap.NotReadyPods) == 0 {
		return false
	}

	for _, pod := range snap.NotReadyPods {
		if !isDeferredSystemAddonPod(pod.Name) {
			return false
		}
	}

	return true
}

func isDeferredSystemAddonPod(name string) bool {
	deferredPrefixes := []string{
		"helm-install-rke2-",
		"rke2-coredns-rke2-coredns-autoscaler-",
		"rke2-metrics-server-",
		"rke2-snapshot-controller-",
		"rke2-snapshot-validation-webhook-",
	}

	for _, prefix := range deferredPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}

	return false
}

func (i *Installer) buildFailureDiagnosis(conn Connection, stage diagnostics.Stage, ctx diagnostics.Context, serviceName string, outputs ...string) *diagnostics.Diagnosis {
	var (
		snap diagnostics.ProbeSnapshot
		err  error
	)

	if ctx.Role == diagnostics.RoleAgent {
		snap, err = diagnostics.CollectAgentSnapshot(conn, ctx)
	} else {
		snap, err = diagnostics.CollectServerSnapshot(conn, ctx)
	}
	if err != nil {
		snap = diagnostics.ProbeSnapshot{}
	}

	for _, output := range outputs {
		snap.JournalHighlights = append(snap.JournalHighlights, diagnostics.HighlightLines(output)...)
	}

	diag := diagnostics.ClassifyFailure(stage, ctx, snap)
	diag.DetailCommands = diagnostics.BuildDetailCommands(ctx, serviceName)
	return diag
}

func roleForInstallType(installType string) diagnostics.Role {
	if installType == "agent" {
		return diagnostics.RoleAgent
	}
	return diagnostics.RoleServer
}

func serviceNameForInstallType(installType string) string {
	if installType == "agent" {
		return RKE2AgentService
	}
	return RKE2ServerService
}

// GetToken retrieves the join token from a server
func (i *Installer) GetToken(conn Connection) (string, error) {
	cmd := fmt.Sprintf("cat %s", RKE2TokenFile)
	stdout, _, err := conn.RunCommand(cmd)
	if err != nil {
		return "", fmt.Errorf("failed to get token: %w", err)
	}

	token := strings.TrimSpace(stdout)
	if token == "" {
		return "", fmt.Errorf("token is empty")
	}

	return token, nil
}

// CopyKubeconfig copies kubeconfig to user's home directory
func (i *Installer) CopyKubeconfig(conn Connection) error {
	logger.Log.Debugf("[%s] Copying kubeconfig...", conn.GetHost())

	commands := []string{
		"mkdir -p ~/.kube",
		fmt.Sprintf("cp %s ~/.kube/config", RKE2KubeconfigFile),
		"chmod 600 ~/.kube/config",
	}

	for _, cmd := range commands {
		if _, _, err := conn.RunCommand(cmd); err != nil {
			return fmt.Errorf("failed to execute '%s': %w", cmd, err)
		}
	}

	return nil
}

// detectLocalArch detects the architecture of the local system
func detectLocalArch() string {
	// Try to run uname -m to get the architecture
	cmd := exec.Command("uname", "-m")
	output, err := cmd.Output()
	if err != nil {
		// Fallback to runtime.GOARCH if uname fails
		logger.Log.Warnf("Failed to detect local architecture using uname, falling back to runtime.GOARCH")
		return normalizeGoArch(runtime.GOARCH)
	}

	arch := strings.TrimSpace(string(output))
	normalized := normalizeArch(arch)
	if normalized == "" {
		logger.Log.Warnf("Unknown local architecture: %s, falling back to amd64", arch)
		return "amd64"
	}

	return normalized
}

// detectRemoteArch detects the architecture of a remote host
func detectRemoteArch(conn Connection) (string, error) {
	stdout, _, err := conn.RunCommand("uname -m")
	if err != nil {
		return "", fmt.Errorf("failed to run uname -m: %w", err)
	}

	arch := strings.TrimSpace(stdout)
	normalized := normalizeArch(arch)
	if normalized == "" {
		return "", fmt.Errorf("unsupported architecture: %s (only amd64/x86_64 and arm64/aarch64 are supported)", arch)
	}

	return normalized, nil
}

// normalizeArch normalizes architecture names to standard format
// x86_64, amd64 -> amd64
// aarch64, arm64 -> arm64
func normalizeArch(arch string) string {
	switch arch {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	default:
		return ""
	}
}

func bootstrapRuntimeArchive(arch string) string {
	return fmt.Sprintf("rke2-runtime-bootstrap-%s.tar.zst", arch)
}

func bootstrapRuntimeImage(rke2Version, arch string) string {
	tag := strings.ReplaceAll(rke2Version, "+", "-")
	return fmt.Sprintf("docker.io/rancher/rke2-runtime:%s-bootstrap-%s", tag, arch)
}

// normalizeGoArch normalizes Go's GOARCH to our standard format
func normalizeGoArch(goarch string) string {
	switch goarch {
	case "amd64":
		return "amd64"
	case "arm64":
		return "arm64"
	default:
		logger.Log.Warnf("Unsupported GOARCH: %s, defaulting to amd64", goarch)
		return "amd64"
	}
}
