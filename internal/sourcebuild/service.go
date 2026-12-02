package sourcebuild

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/check/architecture"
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

	// MultiArch enables heterogeneous amd64 and arm64 chaos nodes.
	MultiArch bool

	// Kubeconfig path
	KubeconfigPath string
}

// Service handles the source build setup
type Service struct {
	config     *Config
	sshManager scope.SSHManager
	checker    *Checker

	chaosNodesByArch         map[string][]*v1alpha1.HostConfig
	chaosNodeArch            map[string]string
	cnbPackagePaths          map[string]string
	cnbImagePackagePath      string
	cnbImagePackageMultiArch bool
	progressOutput           io.Writer
	cnbRelease               *packages.CNBRelease
	cnbReleaseDir            string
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
		config:           config,
		sshManager:       scope.NewSSHManager(),
		checker:          NewChecker(kubeconfigPath),
		chaosNodesByArch: make(map[string][]*v1alpha1.HostConfig),
		chaosNodeArch:    make(map[string]string),
		cnbPackagePaths:  make(map[string]string),
		progressOutput:   os.Stdout,
	}
}

// Setup performs the complete source build setup
func (s *Service) Setup() error {
	if err := s.loadCNBRelease(); err != nil {
		return err
	}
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

	if s.cnbRelease != nil {
		return s.installCNBRelease(chaosNodes)
	}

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
	if err := s.detectChaosArchitectures(chaosNodes); err != nil {
		return nil, err
	}
	if err := s.resolveCNBAssets(); err != nil {
		return nil, err
	}

	return chaosNodes, nil
}

func (s *Service) detectChaosArchitectures(chaosNodes []*v1alpha1.HostConfig) error {
	if s.config.MultiArch && strings.TrimSpace(s.config.Arch) != "" {
		return fmt.Errorf("--multiarch cannot be combined with --arch")
	}

	groups := make(map[string][]*v1alpha1.HostConfig)
	nodeArch := make(map[string]string, len(chaosNodes))
	for _, node := range chaosNodes {
		conn, err := s.sshManager.Connect(node)
		if err != nil {
			return fmt.Errorf("failed to connect to %s for architecture detection: %w", node.Name, err)
		}
		stdout, stderr, err := conn.RunCommand("uname -m")
		if err != nil {
			return fmt.Errorf("failed to detect architecture on %s: %s: %w", node.Name, strings.TrimSpace(stderr), err)
		}
		arch, err := architecture.Normalize(stdout)
		if err != nil {
			return fmt.Errorf("chaos node %s: %w", node.Name, err)
		}
		groups[arch] = append(groups[arch], node)
		nodeArch[node.Name] = arch
	}

	if len(groups) > 1 {
		groupSummary := formatChaosArchitectureGroups(groups)
		if strings.TrimSpace(s.config.Arch) != "" {
			return fmt.Errorf("--arch cannot describe heterogeneous chaos nodes:\n%s\nrerun with: roi addon sourcebuild --multiarch", groupSummary)
		}
		if !s.config.MultiArch {
			return fmt.Errorf("multiple architectures detected on rbd-chaos nodes:\n%s\nrerun with: roi addon sourcebuild --multiarch", groupSummary)
		}
	} else {
		for detectedArch := range groups {
			if s.config.Arch != "" && s.config.Arch != detectedArch {
				return fmt.Errorf("--arch %s does not match chaos node architectures:\n%s\nrerun with: roi addon sourcebuild --arch %s", s.config.Arch, formatChaosArchitectureGroups(groups), detectedArch)
			}
			if s.config.Arch == "" {
				s.config.Arch = detectedArch
			}
		}
	}

	s.chaosNodesByArch = groups
	s.chaosNodeArch = nodeArch
	for arch, nodes := range groups {
		names := make([]string, 0, len(nodes))
		for _, node := range nodes {
			names = append(names, node.Name)
		}
		logger.Log.Infof("  ✓ %s chaos nodes: %v", arch, names)
	}
	return nil
}

func formatChaosArchitectureGroups(groups map[string][]*v1alpha1.HostConfig) string {
	arches := make([]string, 0, len(groups))
	for arch := range groups {
		arches = append(arches, arch)
	}
	sort.Strings(arches)

	lines := make([]string, 0, len(arches))
	for _, arch := range arches {
		names := make([]string, 0, len(groups[arch]))
		for _, node := range groups[arch] {
			names = append(names, node.Name)
		}
		sort.Strings(names)
		lines = append(lines, fmt.Sprintf("  %s: [%s]", arch, strings.Join(names, " ")))
	}
	return strings.Join(lines, "\n")
}

func (s *Service) resolveCNBAssets() error {
	if s.cnbRelease != nil {
		return s.resolveReleaseAssets()
	}
	for arch := range s.chaosNodesByArch {
		path, err := s.ensureCNBPackageForArch(arch)
		if err != nil {
			return err
		}
		s.cnbPackagePaths[arch] = path
	}

	path, multiArch, err := s.selectCNBImagePackage()
	if err != nil {
		return err
	}
	s.cnbImagePackagePath = path
	s.cnbImagePackageMultiArch = multiArch
	return nil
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

		if s.cnbRelease != nil {
			if _, _, err := conn.RunCommand("command -v gzip >/dev/null && command -v tar >/dev/null && command -v sha256sum >/dev/null"); err != nil {
				return fmt.Errorf("gzip, tar and sha256sum are required on chaos node %s", node.Name)
			}
			continue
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
	progress := newByteProgress(
		fmt.Sprintf("Uploading %s to %s", filepath.Base(localPath), host.Name),
		fileSize,
		s.progressOutput,
	)
	progress.Start()

	// For local connections, just copy the file
	sshConn, ok := conn.(*scope.SSHConnectionImpl)
	if !ok {
		// Fallback to simple upload
		err := conn.Upload(localPath, remotePath)
		if err != nil {
			progress.Abort()
			return err
		}
		progress.Complete()
		return nil
	}

	// Check if this is a local connection
	if sshConn.IsLocal() {
		// Local copy with progress
		err := s.localCopyWithProgress(localPath, remotePath, progress)
		if err != nil {
			progress.Abort()
			return err
		}
		progress.Complete()
		return nil
	}

	// Remote upload using sftp-like streaming
	err = s.remoteUploadWithProgress(sshConn, localFile, remotePath, progress)
	if err != nil {
		progress.Abort()
		return err
	}
	progress.Complete()
	return nil
}

// localCopyWithProgress copies a file locally with progress display
func (s *Service) localCopyWithProgress(src, dst string, progress *byteProgress) error {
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

	// Copy with progress
	_, err = io.Copy(io.MultiWriter(dstFile, progressCountingWriter{progress: progress}), srcFile)
	return err
}

// inputCommandRunner keeps uploads on the connection's authenticated execution
// path, so SSH/sudo negotiation completes before archive bytes are sent.
type inputCommandRunner interface {
	RunCommandWithInput(string, io.Reader, io.Writer, io.Writer) error
}

// remoteUploadWithProgress uploads to a host with authenticated streaming input.
func (s *Service) remoteUploadWithProgress(conn inputCommandRunner, localFile *os.File, remotePath string, progress *byteProgress) error {
	progressStderr := newCommandProgressWriter(progress)
	err := conn.RunCommandWithInput(buildProgressUploadCommand(remotePath), localFile, io.Discard, progressStderr)
	progressStderr.Flush()
	if err != nil {
		if detail := progressStderr.ErrorOutput(); detail != "" {
			return fmt.Errorf("upload command failed: %s: %w", detail, err)
		}
		return fmt.Errorf("upload command failed: %w", err)
	}
	return nil
}

func buildProgressUploadCommand(remotePath string) string {
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
	command := fmt.Sprintf("LC_ALL=C dd of=%s bs=1M status=progress", quote(remotePath))
	return "bash -o pipefail -c " + quote(command)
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
	cnbImagesRemotePath := s.cnbImagesRemotePath()
	expectedImages := packages.GetCNBImages(s.cnbImageArch())

	for _, node := range chaosNodes {
		conn, err := s.sshManager.Connect(node)
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", node.Name, err)
		}
		if cnbImagesExist(conn, expectedImages) {
			logger.Log.Infof("  ✓ %s: CNB images already loaded (package transfer skipped)", node.Name)
			continue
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
	if s.cnbImagePackagePath != "" {
		return s.cnbImagePackagePath, nil
	}

	path, multiArch, err := s.selectCNBImagePackage()
	if err != nil {
		return "", err
	}
	s.cnbImagePackagePath = path
	s.cnbImagePackageMultiArch = multiArch
	return path, nil
}

func (s *Service) selectCNBImagePackage() (string, bool, error) {
	multiArchPath := filepath.Join("./offline-packages", "cnb-images-multiarch.tar.zst")
	if s.config.MultiArch {
		if packageExists(multiArchPath) {
			logger.Log.Infof("  ✓ CNB multiarch images package found: %s", multiArchPath)
			return multiArchPath, true, nil
		}
		return "", false, fmt.Errorf("CNB images package not found: %s, please run 'roi download --arch all' first", multiArchPath)
	}

	arch := strings.TrimSpace(s.config.Arch)
	nativePath := filepath.Join("./offline-packages", fmt.Sprintf("cnb-images-%s.tar.zst", arch))
	if packageExists(nativePath) {
		logger.Log.Infof("  ✓ CNB images package found: %s", nativePath)
		return nativePath, false, nil
	}
	if packageExists(multiArchPath) {
		logger.Log.Infof("  ✓ Using CNB multiarch images package for %s nodes: %s", arch, multiArchPath)
		return multiArchPath, true, nil
	}
	return "", false, fmt.Errorf("CNB images package not found: expected %s or %s, please run 'roi download' first", nativePath, multiArchPath)
}

func packageExists(path string) bool {
	pkg := packages.Package{LocalPath: path}
	return pkg.Exists()
}

func (s *Service) cnbImagesRemotePath() string {
	if s.cnbImagePackageMultiArch {
		return "/tmp/cnb-images-multiarch.tar.zst"
	}
	return "/tmp/cnb-images.tar.zst"
}

func (s *Service) cnbImageArch() string {
	if s.config.MultiArch {
		return "all"
	}
	return s.config.Arch
}

func cnbImagesExist(conn scope.SSHConnection, images []string) bool {
	const (
		ctrBin         = "/var/lib/rancher/rke2/bin/ctr"
		containerdSock = "/run/k3s/containerd/containerd.sock"
	)
	for _, image := range images {
		checkCmd := fmt.Sprintf("%s -a %s -n k8s.io images ls -q name==%s 2>/dev/null | head -1",
			ctrBin, containerdSock, image)
		result, _, _ := conn.RunCommand(checkCmd)
		if strings.TrimSpace(result) == "" {
			return false
		}
	}
	return true
}

// loadCNBImages loads CNB images into containerd on chaos nodes and pushes them to Rainbond's image hub.
func (s *Service) loadCNBImages(chaosNodes []*v1alpha1.HostConfig) error {
	const (
		ctrBin         = "/var/lib/rancher/rke2/bin/ctr"
		containerdSock = "/run/k3s/containerd/containerd.sock"
	)

	imageArch := s.cnbImageArch()
	expectedImages := packages.GetCNBImages(imageArch)
	cnbImagesRemotePath := s.cnbImagesRemotePath()
	registryTarget := s.cnbRegistryTarget()
	mappings := retargetCNBImageMappings(packages.GetCNBImageMappings(imageArch), registryTarget)

	tagImage := func(conn scope.SSHConnection, mapping packages.ImageMapping) error {
		rmCmd := fmt.Sprintf("%s -a %s -n k8s.io images rm %s 2>/dev/null",
			ctrBin, containerdSock, mapping.TargetImage)
		conn.RunCommand(rmCmd)

		tagCmd := fmt.Sprintf("%s -a %s -n k8s.io images tag %s %s",
			ctrBin, containerdSock, mapping.SourceImage, mapping.TargetImage)
		if _, stderr, err := conn.RunCommand(tagCmd); err != nil {
			if detail := strings.TrimSpace(stderr); detail != "" {
				return fmt.Errorf("%s: %s: %w", mapping.SourceImage, detail, err)
			}
			return fmt.Errorf("%s: %w", mapping.SourceImage, err)
		}
		return nil
	}

	// Load images on all chaos nodes
	allNodesReady := true
	for _, node := range chaosNodes {
		conn, err := s.sshManager.Connect(node)
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", node.Name, err)
		}

		allExist := cnbImagesExist(conn, expectedImages)

		if allExist {
			logger.Log.Infof("  ✓ %s: CNB images already exist (skipped)", node.Name)
		} else {
			allNodesReady = false
			// Import image content into containerd without eagerly unpacking layers.
			// The sourcebuild flow only needs tag/push here, and unpacking is the
			// most CPU/IO intensive part on single-node installs.
			importFlags := "--no-unpack"
			if s.cnbImagePackageMultiArch {
				importFlags = "--all-platforms --no-unpack"
			}
			sizeCmd := fmt.Sprintf("stat -c %%s %s 2>/dev/null || echo 0", cnbImagesRemotePath)
			sizeOut, _, _ := conn.RunCommand(sizeCmd)
			archiveSize, _ := strconv.ParseInt(strings.TrimSpace(sizeOut), 10, 64)

			progress := newByteProgress(
				fmt.Sprintf("Importing CNB images on %s", node.Name),
				archiveSize,
				s.progressOutput,
			)
			progressStderr := newCommandProgressWriter(progress)
			var stdout strings.Builder
			importCmd := buildCNBImportCommand(cnbImagesRemotePath, ctrBin, containerdSock, importFlags)
			progress.Start()
			err := conn.RunCommandStream(importCmd, &stdout, progressStderr)
			progressStderr.Flush()

			if err != nil {
				progress.Abort()
				logger.Log.Errorf("  ✗ %s: failed to import CNB images", node.Name)
				if stderr := progressStderr.ErrorOutput(); stderr != "" {
					logger.Log.Errorf("    Error: %s", stderr)
				}
				if output := stdout.String(); output != "" {
					logger.Log.Errorf("    Output: %s", output)
				}
				return fmt.Errorf("failed to import CNB images on %s: %w", node.Name, err)
			}
			progress.Complete()
			logger.Log.Infof("  ✓ %s: CNB images imported", node.Name)
		}

		for _, mapping := range mappings {
			if mapping.PushToRegistry {
				continue
			}
			if err := tagImage(conn, mapping); err != nil {
				return fmt.Errorf("failed to tag CNB builder image on %s: %w", node.Name, err)
			}
		}

		// Cleanup temp file
		cleanCmd := fmt.Sprintf("rm -f %s", cnbImagesRemotePath)
		conn.RunCommand(cleanCmd)
	}

	// Push CNB run images to the configured registry from the first node.
	firstNode := chaosNodes[0]
	firstConn, err := s.sshManager.Connect(firstNode)
	if err != nil {
		return fmt.Errorf("failed to connect to %s: %w", firstNode.Name, err)
	}

	pushMappings := make([]packages.ImageMapping, 0, len(mappings))
	for _, mapping := range mappings {
		if mapping.PushToRegistry {
			pushMappings = append(pushMappings, mapping)
		}
	}
	for i, mapping := range pushMappings {
		progress := fmt.Sprintf("[%d/%d]", i+1, len(pushMappings))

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

		if httpCode == "200" && (!s.config.MultiArch || allNodesReady) {
			logger.Log.Infof("  %s ✓ %s already in registry", progress, mapping.TargetImage)
			continue
		}

		if err := tagImage(firstConn, mapping); err != nil {
			return fmt.Errorf("failed to tag CNB run image: %w", err)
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

func buildCNBImportCommand(remotePath, ctrBin, containerdSock, importFlags string) string {
	pipeline := fmt.Sprintf(
		`LC_ALL=C dd if=%s bs=1M status=progress | zstd -d -c | %s -a %s -n k8s.io images import %s -`,
		remotePath, ctrBin, containerdSock, importFlags,
	)
	return fmt.Sprintf("bash -o pipefail -c %q", pipeline)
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

	for _, node := range chaosNodes {
		arch, err := s.architectureForChaosNode(node)
		if err != nil {
			return err
		}
		cnbPackagePath, err := s.ensureCNBPackageForArch(arch)
		if err != nil {
			return fmt.Errorf("failed to ensure CNB package for %s: %w", node.Name, err)
		}
		fileInfo, err := os.Stat(cnbPackagePath)
		if err != nil {
			return fmt.Errorf("failed to stat CNB package for %s: %w", node.Name, err)
		}
		localFileSize := fileInfo.Size()

		conn, err := s.sshManager.Connect(node)
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", node.Name, err)
		}

		// Check if CNB is already set up (BP_DEPENDENCY_MIRROR exists with correct content)
		checkCmd := fmt.Sprintf("cat %s/BP_DEPENDENCY_MIRROR 2>/dev/null", cnbDir)
		existing, _, _ := conn.RunCommand(checkCmd)
		markerCmd := fmt.Sprintf("cat %s/.roi-cnb-arch 2>/dev/null", cnbDir)
		marker, _, _ := conn.RunCommand(markerCmd)
		if strings.TrimSpace(existing) == bpMirrorContent && strings.TrimSpace(marker) == arch {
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
		archMarkerCmd := fmt.Sprintf("echo -n '%s' > %s/.roi-cnb-arch", arch, cnbDir)
		if _, stderr, err := conn.RunCommand(archMarkerCmd); err != nil {
			return fmt.Errorf("failed to write CNB architecture marker on %s: %s, %w", node.Name, stderr, err)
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
	return s.ensureCNBPackageForArch(s.config.Arch)
}

func (s *Service) ensureCNBPackageForArch(arch string) (string, error) {
	if path := s.cnbPackagePaths[arch]; path != "" {
		return path, nil
	}
	packagePath := filepath.Join("./offline-packages",
		fmt.Sprintf("cnb-packages-%s.tar.zst", arch))

	pkg := packages.Package{
		Name:      fmt.Sprintf("cnb-packages-%s.tar.zst", arch),
		LocalPath: packagePath,
	}

	if pkg.Exists() {
		logger.Log.Infof("  ✓ CNB package found: %s", packagePath)
		s.cnbPackagePaths[arch] = packagePath
		return packagePath, nil
	}

	return "", fmt.Errorf("CNB package not found: %s, please run 'roi download' first", packagePath)
}

func (s *Service) architectureForChaosNode(node *v1alpha1.HostConfig) (string, error) {
	if arch := s.chaosNodeArch[node.Name]; arch != "" {
		return arch, nil
	}
	if arch := strings.TrimSpace(s.config.Arch); arch != "" {
		return arch, nil
	}
	return "", fmt.Errorf("architecture for chaos node %s is unknown", node.Name)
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
