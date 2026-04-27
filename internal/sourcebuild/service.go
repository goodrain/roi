package sourcebuild

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// Config holds the configuration for source build setup
type Config struct {
	// Cluster configuration
	Cluster *v1alpha1.Cluster

	// Architecture (amd64 or arm64)
	Arch string

	// Kubeconfig path
	KubeconfigPath string
}

// Service handles the source build setup
type Service struct {
	config     *Config
	sshManager scope.SSHManager
	checker    *Checker
}

type cnbRegistryTarget struct {
	Domain             string
	Namespace          string
	Username           string
	Password           string
	Scheme             string
	InsecureSkipVerify bool
}

// NewService creates a new source build service
func NewService(config *Config) *Service {
	kubeconfigPath := config.KubeconfigPath
	if kubeconfigPath == "" {
		kubeconfigPath = "/etc/rancher/rke2/rke2.yaml"
	}

	return &Service{
		config:     config,
		sshManager: scope.NewSSHManager(),
		checker:    NewChecker(kubeconfigPath),
	}
}

// Setup performs the complete source build setup
func (s *Service) Setup() error {
	logger.Log.Info("🔧 Rainbond Source Build Setup")
	logger.Log.Info(strings.Repeat("=", 50))

	totalSteps := 5

	logger.Log.Info(renderStepHeader(1, totalSteps, "check-cluster"))
	chaosNodes, err := s.checkCluster()
	if err != nil {
		logger.Log.Error(renderStepFailure(1, totalSteps, "check-cluster", err.Error()))
		return fmt.Errorf("cluster check failed: %w", err)
	}
	logger.Log.Info(renderStepSuccess(1, totalSteps, "check-cluster"))

	logger.Log.Info(renderStepHeader(2, totalSteps, "setup-cnb"))
	if err := s.setupCNB(chaosNodes); err != nil {
		logger.Log.Error(renderStepFailure(2, totalSteps, "setup-cnb", err.Error()))
		return fmt.Errorf("failed to setup CNB packages: %w", err)
	}
	logger.Log.Info(renderStepSuccess(2, totalSteps, "setup-cnb"))

	logger.Log.Info(renderStepHeader(3, totalSteps, "distribute-cnb-images"))
	if err := s.distributeCNBImages(chaosNodes); err != nil {
		logger.Log.Error(renderStepFailure(3, totalSteps, "distribute-cnb-images", err.Error()))
		return fmt.Errorf("failed to distribute CNB images: %w", err)
	}
	logger.Log.Info(renderStepSuccess(3, totalSteps, "distribute-cnb-images"))

	logger.Log.Info(renderStepHeader(4, totalSteps, "load-cnb-images"))
	if err := s.loadCNBImages(chaosNodes); err != nil {
		logger.Log.Error(renderStepFailure(4, totalSteps, "load-cnb-images", err.Error()))
		return fmt.Errorf("failed to load CNB images: %w", err)
	}
	logger.Log.Info(renderStepSuccess(4, totalSteps, "load-cnb-images"))

	logger.Log.Info(renderStepHeader(5, totalSteps, "verify-cnb"))
	s.verifyCNB(chaosNodes)
	logger.Log.Info(renderStepSuccess(5, totalSteps, "verify-cnb"))

	// Success summary
	logger.Log.Info(strings.Repeat("=", 50))
	logger.Log.Info("✅ Source build service installed successfully!")
	logger.Log.Info("You can now use source code build in Rainbond.")

	return nil
}

// checkCluster checks if the cluster is ready and returns chaos nodes
func (s *Service) checkCluster() ([]*v1alpha1.HostConfig, error) {
	// Check Kubernetes cluster
	if err := s.checker.CheckKubernetes(); err != nil {
		return nil, fmt.Errorf("kubernetes check failed: %w", err)
	}
	logger.Log.Info("  ✓ Kubernetes cluster is ready")

	// Check Rainbond deployment
	podCount, err := s.checker.CheckRainbond()
	if err != nil {
		return nil, fmt.Errorf("rainbond check failed: %w", err)
	}
	logger.Log.Infof("  ✓ Rainbond is running (%d pods ready)", podCount)

	// Get chaos nodes
	chaosNodes := s.getChaosNodes()
	if len(chaosNodes) == 0 {
		return nil, fmt.Errorf("no chaos nodes found in cluster configuration")
	}

	nodeNames := make([]string, len(chaosNodes))
	for i, node := range chaosNodes {
		nodeNames[i] = node.Name
	}
	logger.Log.Infof("  ✓ Found %d chaos node(s): %v", len(chaosNodes), nodeNames)

	if err := s.checkChaosNodePrerequisites(chaosNodes); err != nil {
		return nil, err
	}

	return chaosNodes, nil
}

// getChaosNodes returns the chaos nodes from cluster configuration
func (s *Service) getChaosNodes() []*v1alpha1.HostConfig {
	// First try to get nodes with chaos role
	chaosNodes := s.config.Cluster.GetChaosHosts()
	if len(chaosNodes) > 0 {
		return chaosNodes
	}

	// Fall back to master nodes (default chaos nodes in single-node setup)
	return s.config.Cluster.GetHostsByRole("master")
}

func (s *Service) checkChaosNodePrerequisites(chaosNodes []*v1alpha1.HostConfig) error {
	for _, node := range chaosNodes {
		conn, err := s.sshManager.Connect(node)
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", node.Name, err)
		}

		if _, stderr, err := conn.RunCommand("command -v zstd >/dev/null 2>&1"); err != nil {
			if strings.TrimSpace(stderr) != "" {
				return fmt.Errorf("zstd is required on chaos node %s: %s", node.Name, strings.TrimSpace(stderr))
			}
			return fmt.Errorf("zstd is required on chaos node %s, please install it before running 'roi addon sourcebuild'", node.Name)
		}

		logger.Log.Infof("  ✓ %s: zstd is installed", node.Name)
	}

	return nil
}

// uploadWithProgress uploads a file to remote host with progress display
func (s *Service) uploadWithProgress(host *v1alpha1.HostConfig, localPath, remotePath string, fileSize int64) error {
	// Open local file
	localFile, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("failed to open local file: %w", err)
	}
	defer localFile.Close()

	// Connect to host
	conn, err := s.sshManager.Connect(host)
	if err != nil {
		return fmt.Errorf("failed to connect: %w", err)
	}

	// For local connections, just copy the file
	sshConn, ok := conn.(*scope.SSHConnectionImpl)
	if !ok {
		// Fallback to simple upload
		return conn.Upload(localPath, remotePath)
	}

	// Check if this is a local connection
	if sshConn.IsLocal() {
		// Local copy with progress
		return s.localCopyWithProgress(localPath, remotePath, fileSize)
	}

	// Remote upload using sftp-like streaming
	return s.remoteUploadWithProgress(sshConn, localFile, remotePath, fileSize)
}

// localCopyWithProgress copies a file locally with progress display
func (s *Service) localCopyWithProgress(src, dst string, totalSize int64) error {
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer srcFile.Close()

	// Ensure destination directory exists
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}

	dstFile, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer dstFile.Close()

	// Create progress writer
	progress := &progressWriter{
		total:     totalSize,
		startTime: time.Now(),
	}

	// Copy with progress
	_, err = io.Copy(io.MultiWriter(dstFile, progress), srcFile)
	fmt.Print("\r" + strings.Repeat(" ", 80) + "\r") // Clear progress line
	return err
}

// remoteUploadWithProgress uploads to remote host with progress display
func (s *Service) remoteUploadWithProgress(conn *scope.SSHConnectionImpl, localFile *os.File, remotePath string, totalSize int64) error {
	// Get SSH client
	client := conn.GetClient()
	if client == nil {
		return fmt.Errorf("no SSH client available")
	}

	// Create SFTP-like upload using SSH session with cat
	session, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	// Use cat to write file on remote
	cmd := fmt.Sprintf("cat > %s", remotePath)
	stdin, err := session.StdinPipe()
	if err != nil {
		return fmt.Errorf("failed to get stdin pipe: %w", err)
	}

	if err := session.Start(cmd); err != nil {
		return fmt.Errorf("failed to start command: %w", err)
	}

	// Create progress writer
	progress := &progressWriter{
		total:     totalSize,
		startTime: time.Now(),
	}

	// Copy with progress
	_, err = io.Copy(io.MultiWriter(stdin, progress), localFile)
	stdin.Close()
	fmt.Print("\r" + strings.Repeat(" ", 80) + "\r") // Clear progress line

	if err != nil {
		return fmt.Errorf("failed to upload: %w", err)
	}

	if err := session.Wait(); err != nil {
		return fmt.Errorf("upload command failed: %w", err)
	}

	return nil
}

// progressWriter implements io.Writer with progress display
type progressWriter struct {
	total     int64
	written   int64
	startTime time.Time
	lastPrint time.Time
}

func (pw *progressWriter) Write(p []byte) (int, error) {
	n := len(p)
	pw.written += int64(n)

	// Update progress every 100ms
	now := time.Now()
	if now.Sub(pw.lastPrint) < 100*time.Millisecond && pw.written < pw.total {
		return n, nil
	}
	pw.lastPrint = now

	// Calculate progress
	percent := float64(pw.written) / float64(pw.total) * 100
	if percent > 100 {
		percent = 100
	}

	// Calculate speed
	elapsed := now.Sub(pw.startTime).Seconds()
	var speed float64
	if elapsed > 0 {
		speed = float64(pw.written) / elapsed
	}

	// Calculate ETA
	var eta string
	if speed > 0 {
		remaining := float64(pw.total-pw.written) / speed
		if remaining < 60 {
			eta = fmt.Sprintf("%.0fs", remaining)
		} else {
			eta = fmt.Sprintf("%.1fm", remaining/60)
		}
	} else {
		eta = "..."
	}

	// Build progress bar
	barWidth := 30
	filled := int(percent / 100 * float64(barWidth))
	if filled > barWidth {
		filled = barWidth
	}
	bar := strings.Repeat("=", filled) + strings.Repeat(" ", barWidth-filled)

	// Print progress
	fmt.Printf("\r    [%s] %.1f%% %s/%s %s/s ETA: %s",
		bar,
		percent,
		humanizeBytes(pw.written),
		humanizeBytes(pw.total),
		humanizeBytes(int64(speed)),
		eta)

	return n, nil
}

// humanizeBytes converts bytes to human-readable format
func humanizeBytes(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	units := []string{"KB", "MB", "GB", "TB"}
	return fmt.Sprintf("%.1f %s", float64(bytes)/float64(div), units[exp])
}

// distributeCNBImages downloads and distributes CNB image package to chaos nodes
func (s *Service) distributeCNBImages(chaosNodes []*v1alpha1.HostConfig) error {
	const cnbImagesRemotePath = "/tmp/cnb-images.tar.zst"

	// Ensure CNB images package is available locally
	cnbImagesPath, err := s.ensureCNBImagePackage()
	if err != nil {
		return fmt.Errorf("failed to ensure CNB images package: %w", err)
	}

	fileInfo, err := os.Stat(cnbImagesPath)
	if err != nil {
		return fmt.Errorf("failed to stat CNB images package: %w", err)
	}
	localFileSize := fileInfo.Size()

	for _, node := range chaosNodes {
		conn, err := s.sshManager.Connect(node)
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", node.Name, err)
		}

		// Check if file already exists on remote with same size
		sizeCmd := fmt.Sprintf("stat -c %%s %s 2>/dev/null || echo 0", cnbImagesRemotePath)
		sizeOut, _, _ := conn.RunCommand(sizeCmd)
		remoteFileSize := strings.TrimSpace(sizeOut)

		if remoteFileSize == fmt.Sprintf("%d", localFileSize) {
			logger.Log.Infof("  ✓ %s: CNB images package already exists (skipped)", node.Name)
			continue
		}

		logger.Log.Infof("  Transferring CNB images to %s (%s)...", node.Name, humanizeBytes(localFileSize))
		if err := s.uploadWithProgress(node, cnbImagesPath, cnbImagesRemotePath, localFileSize); err != nil {
			return fmt.Errorf("failed to upload CNB images to %s: %w", node.Name, err)
		}

		logger.Log.Infof("  ✓ %s: transferred", node.Name)
	}

	return nil
}

// ensureCNBImagePackage ensures the CNB images package is available locally
func (s *Service) ensureCNBImagePackage() (string, error) {
	packagePath := filepath.Join("./offline-packages",
		fmt.Sprintf("cnb-images-%s.tar.zst", s.config.Arch))

	pkg := packages.Package{
		Name:      fmt.Sprintf("cnb-images-%s.tar.zst", s.config.Arch),
		LocalPath: packagePath,
	}

	if pkg.Exists() {
		logger.Log.Infof("  ✓ CNB images package found: %s", packagePath)
		return packagePath, nil
	}

	return "", fmt.Errorf("CNB images package not found: %s, please run 'roi download' first", packagePath)
}

// loadCNBImages loads CNB images into containerd on chaos nodes and pushes them to Rainbond's image hub.
func (s *Service) loadCNBImages(chaosNodes []*v1alpha1.HostConfig) error {
	const (
		cnbImagesRemotePath = "/tmp/cnb-images.tar.zst"
		ctrBin              = "/var/lib/rancher/rke2/bin/ctr"
		containerdSock      = "/run/k3s/containerd/containerd.sock"
	)

	expectedImages := packages.GetCNBImages(s.config.Arch)

	// Load images on all chaos nodes
	for _, node := range chaosNodes {
		conn, err := s.sshManager.Connect(node)
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", node.Name, err)
		}

		// Check if all CNB images already exist
		allExist := true
		for _, img := range expectedImages {
			checkCmd := fmt.Sprintf("%s -a %s -n k8s.io images ls -q name==%s 2>/dev/null | head -1",
				ctrBin, containerdSock, img)
			digest, _, _ := conn.RunCommand(checkCmd)
			if strings.TrimSpace(digest) == "" {
				allExist = false
				break
			}
		}

		if allExist {
			logger.Log.Infof("  ✓ %s: CNB images already exist (skipped)", node.Name)
		} else {
			spinnerMsg := fmt.Sprintf("  Importing CNB images on %s...", node.Name)
			spinner := logger.NewSpinner(spinnerMsg)
			spinner.Start()

			// Import image content into containerd without eagerly unpacking layers.
			// The sourcebuild flow only needs tag/push here, and unpacking is the
			// most CPU/IO intensive part on single-node installs.
			importCmd := fmt.Sprintf("zstd -d -c %s | %s -a %s -n k8s.io images import --no-unpack - 2>&1",
				cnbImagesRemotePath, ctrBin, containerdSock)
			stdout, stderr, err := conn.RunCommand(importCmd)
			spinner.Stop()

			if err != nil {
				logger.Log.Errorf("  ✗ %s: failed to import CNB images", node.Name)
				if stderr != "" {
					logger.Log.Errorf("    Error: %s", stderr)
				}
				if stdout != "" {
					logger.Log.Errorf("    Output: %s", stdout)
				}
				return fmt.Errorf("failed to import CNB images on %s: %w", node.Name, err)
			}
			logger.Log.Infof("  ✓ %s: CNB images imported", node.Name)
		}

		// Cleanup temp file
		cleanCmd := fmt.Sprintf("rm -f %s", cnbImagesRemotePath)
		conn.RunCommand(cleanCmd)
	}

	// Push CNB images to the configured registry from first node
	firstNode := chaosNodes[0]
	firstConn, err := s.sshManager.Connect(firstNode)
	if err != nil {
		return fmt.Errorf("failed to connect to %s: %w", firstNode.Name, err)
	}

	registryTarget := s.cnbRegistryTarget()
	mappings := retargetCNBImageMappings(packages.GetCNBImageMappings(s.config.Arch), registryTarget)
	for i, mapping := range mappings {
		progress := fmt.Sprintf("[%d/%d]", i+1, len(mappings))

		// Check if target image already in registry
		registryCheckCmd := fmt.Sprintf(
			"curl -s -o /dev/null -w '%%{http_code}' %s--user %s:%s %s://%s/v2/%s/manifests/%s 2>/dev/null",
			curlInsecureFlag(registryTarget),
			registryTarget.Username, registryTarget.Password,
			registryTarget.Scheme, registryTarget.Domain,
			extractImageName(mapping.TargetImage),
			extractImageTag(mapping.TargetImage))
		httpCode, _, _ := firstConn.RunCommand(registryCheckCmd)
		httpCode = strings.TrimSpace(httpCode)

		if httpCode == "200" {
			logger.Log.Infof("  %s ✓ %s already in registry", progress, mapping.TargetImage)
			continue
		}

		// Tag
		rmCmd := fmt.Sprintf("%s -a %s -n k8s.io images rm %s 2>/dev/null",
			ctrBin, containerdSock, mapping.TargetImage)
		firstConn.RunCommand(rmCmd)

		tagCmd := fmt.Sprintf("%s -a %s -n k8s.io images tag %s %s",
			ctrBin, containerdSock, mapping.SourceImage, mapping.TargetImage)
		if _, stderr, err := firstConn.RunCommand(tagCmd); err != nil {
			return fmt.Errorf("failed to tag CNB image %s: %s, %w", mapping.SourceImage, stderr, err)
		}

		// Push
		spinnerMsg := fmt.Sprintf("  %s Pushing %s...", progress, mapping.TargetImage)
		spinner := logger.NewSpinner(spinnerMsg)
		spinner.Start()

		pushCmd := fmt.Sprintf("%s -a %s -n k8s.io images push %s--user %s:%s %s 2>&1",
			ctrBin, containerdSock, ctrRegistryFlags(registryTarget),
			registryTarget.Username, registryTarget.Password, mapping.TargetImage)
		stdout, stderr, err := firstConn.RunCommand(pushCmd)
		spinner.Stop()

		if err != nil {
			logger.Log.Errorf("  %s ✗ %s failed to push", progress, mapping.TargetImage)
			if stderr != "" {
				logger.Log.Errorf("    Error: %s", stderr)
			}
			if stdout != "" {
				logger.Log.Errorf("    Output: %s", stdout)
			}
			return fmt.Errorf("failed to push CNB image %s: %w", mapping.TargetImage, err)
		}

		logger.Log.Infof("  %s ✓ %s pushed", progress, mapping.TargetImage)
	}

	return nil
}

func (s *Service) cnbRegistryTarget() cnbRegistryTarget {
	target := cnbRegistryTarget{
		Domain:   "goodrain.me",
		Username: "admin",
		Password: "admin1234",
		Scheme:   "http",
	}

	if s.config == nil || s.config.Cluster == nil || !s.config.Cluster.Registry.External.Enabled {
		return target
	}

	external := s.config.Cluster.Registry.External
	domain := strings.TrimSpace(external.Domain)
	if domain == "" {
		return target
	}

	scheme := strings.ToLower(strings.TrimSpace(external.Scheme))
	if scheme == "" {
		scheme = "https"
	}

	return cnbRegistryTarget{
		Domain:             domain,
		Namespace:          strings.Trim(strings.TrimSpace(external.Namespace), "/"),
		Username:           external.Username,
		Password:           external.Password,
		Scheme:             scheme,
		InsecureSkipVerify: external.InsecureSkipVerify,
	}
}

func retargetCNBImageMappings(mappings []packages.ImageMapping, target cnbRegistryTarget) []packages.ImageMapping {
	retargeted := make([]packages.ImageMapping, 0, len(mappings))
	for _, mapping := range mappings {
		mapping.TargetImage = target.targetImage(mapping.TargetImage)
		retargeted = append(retargeted, mapping)
	}
	return retargeted
}

func (target cnbRegistryTarget) targetImage(imageRef string) string {
	imagePath := imageRef
	if idx := strings.Index(imagePath, "/"); idx != -1 {
		imagePath = imagePath[idx+1:]
	}

	prefix := strings.TrimSuffix(target.Domain, "/")
	if target.Namespace != "" {
		prefix += "/" + target.Namespace
	}
	return prefix + "/" + imagePath
}

func curlInsecureFlag(target cnbRegistryTarget) string {
	if target.Scheme == "https" && target.InsecureSkipVerify {
		return "-k "
	}
	return ""
}

func ctrRegistryFlags(target cnbRegistryTarget) string {
	switch {
	case target.Scheme == "http":
		return "--plain-http "
	case target.Scheme == "https" && target.InsecureSkipVerify:
		return "--skip-verify "
	default:
		return ""
	}
}

// setupCNB downloads, distributes, and extracts CNB packages on chaos nodes
func (s *Service) setupCNB(chaosNodes []*v1alpha1.HostConfig) error {
	const (
		cnbDir          = "/opt/rainbond/grdata/cnb"
		cnbRemotePath   = "/tmp/cnb-packages.tar.zst"
		bpMirrorContent = "file://../../../../grdata/cnb"
	)

	// Step 1: Ensure CNB package is available locally
	cnbPackagePath, err := s.ensureCNBPackage()
	if err != nil {
		return fmt.Errorf("failed to ensure CNB package: %w", err)
	}

	// Get local file size
	fileInfo, err := os.Stat(cnbPackagePath)
	if err != nil {
		return fmt.Errorf("failed to stat CNB package: %w", err)
	}
	localFileSize := fileInfo.Size()

	for _, node := range chaosNodes {
		conn, err := s.sshManager.Connect(node)
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", node.Name, err)
		}

		// Check if CNB is already set up (BP_DEPENDENCY_MIRROR exists with correct content)
		checkCmd := fmt.Sprintf("cat %s/BP_DEPENDENCY_MIRROR 2>/dev/null", cnbDir)
		existing, _, _ := conn.RunCommand(checkCmd)
		if strings.TrimSpace(existing) == bpMirrorContent {
			// Also verify dist directory exists
			distCheck := fmt.Sprintf("ls %s/dist/ >/dev/null 2>&1 && echo ok", cnbDir)
			distOut, _, _ := conn.RunCommand(distCheck)
			if strings.TrimSpace(distOut) == "ok" {
				logger.Log.Infof("  ✓ %s: CNB already configured (skipped)", node.Name)
				continue
			}
		}

		// Step 2: Transfer CNB package to node
		sizeCmd := fmt.Sprintf("stat -c %%s %s 2>/dev/null || echo 0", cnbRemotePath)
		sizeOut, _, _ := conn.RunCommand(sizeCmd)
		remoteFileSize := strings.TrimSpace(sizeOut)

		if remoteFileSize != fmt.Sprintf("%d", localFileSize) {
			logger.Log.Infof("  Transferring CNB package to %s (%s)...", node.Name, humanizeBytes(localFileSize))
			if err := s.uploadWithProgress(node, cnbPackagePath, cnbRemotePath, localFileSize); err != nil {
				return fmt.Errorf("failed to upload CNB package to %s: %w", node.Name, err)
			}
		}

		// Step 3: Extract CNB package
		logger.Log.Infof("  Extracting CNB package on %s...", node.Name)
		extractCmd := fmt.Sprintf("mkdir -p %s && zstd -d -c %s | tar -xf - -C %s", cnbDir, cnbRemotePath, cnbDir)
		if _, stderr, err := conn.RunCommand(extractCmd); err != nil {
			return fmt.Errorf("failed to extract CNB package on %s: %s, %w", node.Name, stderr, err)
		}

		// Step 4: Write BP_DEPENDENCY_MIRROR
		mirrorCmd := fmt.Sprintf("echo -n '%s' > %s/BP_DEPENDENCY_MIRROR", bpMirrorContent, cnbDir)
		if _, stderr, err := conn.RunCommand(mirrorCmd); err != nil {
			return fmt.Errorf("failed to write BP_DEPENDENCY_MIRROR on %s: %s, %w", node.Name, stderr, err)
		}

		// Cleanup remote temp file
		cleanCmd := fmt.Sprintf("rm -f %s", cnbRemotePath)
		conn.RunCommand(cleanCmd)

		logger.Log.Infof("  ✓ %s: CNB configured", node.Name)
	}

	return nil
}

// ensureCNBPackage ensures the CNB package is available locally
func (s *Service) ensureCNBPackage() (string, error) {
	packagePath := filepath.Join("./offline-packages",
		fmt.Sprintf("cnb-packages-%s.tar.zst", s.config.Arch))

	pkg := packages.Package{
		Name:      fmt.Sprintf("cnb-packages-%s.tar.zst", s.config.Arch),
		LocalPath: packagePath,
	}

	if pkg.Exists() {
		logger.Log.Infof("  ✓ CNB package found: %s", packagePath)
		return packagePath, nil
	}

	return "", fmt.Errorf("CNB package not found: %s, please run 'roi download' first", packagePath)
}

// verifyCNB verifies CNB setup on chaos nodes
func (s *Service) verifyCNB(chaosNodes []*v1alpha1.HostConfig) {
	for _, node := range chaosNodes {
		conn, err := s.sshManager.Connect(node)
		if err != nil {
			logger.Log.Warnf("  %s: failed to connect for verification", node.Name)
			continue
		}

		// Check BP_DEPENDENCY_MIRROR
		checkCmd := "cat /opt/rainbond/grdata/cnb/BP_DEPENDENCY_MIRROR 2>/dev/null"
		content, _, _ := conn.RunCommand(checkCmd)
		content = strings.TrimSpace(content)

		if content == "file://../../../../grdata/cnb" {
			logger.Log.Infof("  ✓ %s: CNB verified", node.Name)
		} else {
			logger.Log.Warnf("  %s: BP_DEPENDENCY_MIRROR not set correctly", node.Name)
		}
	}
}

// Close closes all connections
func (s *Service) Close() error {
	return s.sshManager.Close()
}

// extractImageName extracts the image name from a full image reference
// e.g., "goodrain.me/builder:latest-amd64" -> "builder"
func extractImageName(imageRef string) string {
	// Remove registry prefix if present
	ref := imageRef
	if idx := strings.Index(ref, "/"); idx != -1 {
		ref = ref[idx+1:]
	}
	// Remove tag
	if idx := strings.Index(ref, ":"); idx != -1 {
		ref = ref[:idx]
	}
	return ref
}

// extractImageTag extracts the tag from a full image reference
// e.g., "goodrain.me/builder:latest-amd64" -> "latest-amd64"
func extractImageTag(imageRef string) string {
	if idx := strings.LastIndex(imageRef, ":"); idx != -1 {
		return imageRef[idx+1:]
	}
	return "latest"
}
