package install

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/check/preflight"
	"github.com/rainbond/rainbond-offline-installer/internal/storage/nfs"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"github.com/rainbond/rainbond-offline-installer/pkg/service"
)

// Executor orchestrates the installation process
type Executor struct {
	clusterScope  *scope.ClusterScope
	mode          InstallMode
	packageMode   PackageMode // online, offline, auto
	diskIOChecked bool        // successful check in this execution only, never persisted
}

// NewExecutor creates a new installation executor
func NewExecutor(cluster *v1alpha1.Cluster, opts *InstallOptions) (*Executor, error) {
	// Determine installation mode
	mode := opts.Mode
	if mode == ModeAuto {
		mode = DetermineMode(cluster)
	}

	// Validate mode compatibility
	if err := ValidateMode(mode, cluster); err != nil {
		return nil, fmt.Errorf("mode validation failed: %w", err)
	}

	// Resolve package mode (online/offline)
	var packageMode PackageMode
	if opts != nil && opts.PackageMode != "" {
		packageMode = PackageMode(opts.PackageMode)
		logger.Log.Infof("Using %s mode (--mode %s)", strings.ToUpper(string(packageMode)), packageMode)
	} else {
		packageMode = DetectPackageMode(cluster, opts.MultiArch)
	}

	// Validate package mode
	if err := ValidatePackageMode(packageMode, cluster, opts.MultiArch); err != nil {
		return nil, fmt.Errorf("package mode validation failed: %w", err)
	}

	// Create cluster scope
	clusterScope, err := scope.NewClusterScope(cluster, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to create cluster scope: %w", err)
	}

	// Initialize managers
	clusterScope.SSHManager = scope.NewSSHManager()
	clusterScope.FileManager = scope.NewFileManager()

	return &Executor{
		clusterScope: clusterScope,
		mode:         mode,
		packageMode:  packageMode,
	}, nil
}

// Execute runs the installation process
func (e *Executor) Execute() error {
	logger.Log.Info("🚀 Starting Rainbond Installation")
	logger.Log.Info(strings.Repeat("=", 50))
	logger.Log.Infof("Mode: %s", e.mode)
	logger.Log.Infof("Package Mode: %s", e.packageMode)
	logger.Log.Infof("Hosts: %d\n", len(e.clusterScope.Cluster.Hosts))

	// Get required phases
	phases := GetRequiredPhases(e.mode, e.clusterScope.Cluster)

	// Execute each phase
	for i, phase := range phases {
		phaseIndex := i + 1
		logger.Log.Info(renderPhaseHeader(phaseIndex, len(phases), phase))

		if err := e.executePhase(phase); err != nil {
			logger.Log.Error(renderPhaseFailure(phaseIndex, len(phases), phase, err.Error()))
			return fmt.Errorf("phase %s failed: %w", phase, err)
		}

		logger.Log.Info(renderPhaseSuccess(phaseIndex, len(phases), phase))
	}

	logger.Log.Info("✅ Installation completed successfully!")
	return nil
}

// ExecutePhase executes a single installation phase (public method for external use)
func (e *Executor) ExecutePhase(phase string) error {
	return e.executePhase(phase)
}

// executePhase executes a single installation phase
func (e *Executor) executePhase(phase string) error {
	switch phase {
	case "prepare":
		return e.phasePrepare()
	case "rke2":
		return e.phaseRKE2()
	case "nfs":
		return e.phaseNFS()
	case "mysql":
		return e.phaseMySQL()
	case "rainbond":
		return e.phaseRainbond()
	// Storage-specific phases
	case "storage-nfs":
		return e.phaseStorageNFS()
	case "storage-nfs-provisioner":
		return e.phaseStorageNFSProvisioner()
	default:
		return fmt.Errorf("unknown phase: %s", phase)
	}
}

func (e *Executor) phasePrepare() error {
	e.diskIOChecked = false
	logger.Log.Info("Preparing environment...")

	runner := preflight.NewRunner(e.clusterScope)
	report := preflight.NewReport()

	logger.Log.Info("message: [prepare] Validate")
	if err := runner.Validate(report); err != nil {
		e.logPrepareReport(report)
		return fmt.Errorf("prepare validation failed: %w", err)
	}
	if report.HasHardBlockers() {
		e.logPrepareReport(report)
		return fmt.Errorf("prepare validation found blocking issues: %s", preflight.SummarizeBlockingIssues(report))
	}

	logger.Log.Info("message: [prepare] Remediate")
	if err := runner.Remediate(report); err != nil {
		e.logPrepareReport(report)
		return fmt.Errorf("prepare remediation failed: %w", err)
	}

	logger.Log.Info("message: [prepare] Verify")
	if err := runner.Verify(report); err != nil {
		e.logPrepareReport(report)
		return fmt.Errorf("prepare verification failed: %w", err)
	}

	e.logPrepareReport(report)
	if report.HasBlockers() {
		return fmt.Errorf("prepare did not resolve all blocking issues: %s", preflight.SummarizeBlockingIssues(report))
	}

	logger.Log.Success("Prepare completed")
	e.diskIOChecked = true
	return nil
}

// ensureDiskIO also protects callers that invoke the RKE2 phase directly.
func (e *Executor) ensureDiskIO() error {
	if e.diskIOChecked {
		return nil
	}
	if e.clusterScope == nil {
		return fmt.Errorf("disk IO validation requires cluster scope")
	}
	report := preflight.NewReport()
	err := preflight.NewDiskIOValidator(e.clusterScope.Cluster, e.clusterScope.SSHManager).Validate(report)
	e.logPrepareReport(report)
	if err != nil {
		return fmt.Errorf("disk IO validation failed: %w", err)
	}
	if report.HasHardBlockers() {
		return fmt.Errorf("disk IO validation blocked installation: %s", preflight.SummarizeBlockingIssues(report))
	}
	e.diskIOChecked = true
	return nil
}

func (e *Executor) logPrepareReport(report *preflight.Report) {
	for _, line := range preflight.RenderLogLines(report) {
		switch line.Level {
		case "warning":
			logger.Log.Warn(line.Text)
		case "error":
			logger.Log.Error(line.Text)
		default:
			logger.Log.Info(line.Text)
		}
	}
}

// phaseRKE2 installs RKE2 Kubernetes
func (e *Executor) phaseRKE2() error {
	if err := e.ensureDiskIO(); err != nil {
		return err
	}
	// RKE2 installation is cluster-wide, not per-machine
	// So we use a different approach - call RKE2 installer directly with cluster config

	// Use the first server node for cluster-wide RKE2 installation.
	firstServer := e.clusterScope.Cluster.GetFirstServer()
	if firstServer == nil {
		return fmt.Errorf("no server node found for RKE2 installation")
	}

	// Create machine scope for the first server.
	machineScope, err := scope.NewMachineScope(e.clusterScope, firstServer)
	if err != nil {
		return fmt.Errorf("failed to create machine scope: %w", err)
	}

	// Connect to the first server
	conn, err := e.clusterScope.SSHManager.Connect(firstServer)
	if err != nil {
		return fmt.Errorf("failed to connect to first server: %w", err)
	}
	machineScope.Connection = conn

	// Create Kubernetes service
	k8sService := service.NewKubernetesService(machineScope)

	// Install RKE2 (this handles all nodes)
	logger.Log.Info("message: [rke2] installing Kubernetes cluster")
	if err := k8sService.InstallRKE2(); err != nil {
		return fmt.Errorf("failed to install RKE2: %w", err)
	}

	logger.Log.Info("success: [rke2] Kubernetes cluster installed successfully")

	return nil
}

// phaseNFS sets up NFS storage
func (e *Executor) phaseNFS() error {
	cluster := e.clusterScope.Cluster
	if !cluster.Storage.NFS.Enabled {
		logger.Log.Info("message: [nfs] NFS is disabled, skipping")
		return nil
	}

	if cluster.Storage.NFS.IsExternalNFS() {
		// External NFS mode: skip server installation, use external NAS directly
		logger.Log.Infof("message: [nfs] using external NFS server %s:%s", cluster.Storage.NFS.Server, cluster.Storage.NFS.SharePath)
	} else {
		// Internal NFS mode: install NFS server on designated node
		// Get NFS server host
		nfsHost := cluster.GetNFSServerHost()
		if nfsHost == nil {
			return fmt.Errorf("NFS is enabled but no NFS server configured")
		}

		logger.Log.Infof("message: [nfs] setting up NFS server on %s", nfsHost.Name)

		// Create machine scope for NFS server
		machineScope, err := scope.NewMachineScope(e.clusterScope, nfsHost)
		if err != nil {
			return fmt.Errorf("failed to create machine scope: %w", err)
		}

		// Connect to NFS server
		conn, err := e.clusterScope.SSHManager.Connect(nfsHost)
		if err != nil {
			return fmt.Errorf("failed to connect to NFS server: %w", err)
		}
		machineScope.Connection = conn

		// Create storage service
		storageService := service.NewStorageService(machineScope)

		// Setup NFS server
		if err := storageService.SetupNFSServer(); err != nil {
			return fmt.Errorf("failed to setup NFS server: %w", err)
		}

		logger.Log.Infof("success: [nfs] NFS server configured on %s", nfsHost.Name)
	}

	// Install NFS client on all nodes first
	logger.Log.Info("message: [nfs] ensuring NFS client on all nodes")
	nfsService := nfs.NewService(cluster, e.clusterScope.SSHManager, e.clusterScope.Options.PackageMode)
	clientReady := 0

	for _, host := range cluster.GetAllHosts() {
		conn, err := e.clusterScope.SSHManager.Connect(host)
		if err != nil {
			logger.Log.Warnf("Failed to connect to %s: %v (skipping NFS client installation)", host.Name, err)
			continue
		}

		if err := nfsService.InstallClient(conn); err != nil {
			logger.Log.Warnf("Failed to install NFS client on %s: %v (continuing anyway)", host.Name, err)
			// Not fatal - some nodes might already have it installed
			continue
		}
		clientReady++
	}
	logger.Log.Infof("success: [nfs] NFS client ready on %d node(s)", clientReady)

	// Install NFS provisioner in Kubernetes
	// Connect to first master to install NFS provisioner
	firstMaster := cluster.GetFirstMaster()
	if firstMaster == nil {
		return fmt.Errorf("no master node found for NFS provisioner installation")
	}

	logger.Log.Infof("message: [nfs] installing NFS provisioner from %s", firstMaster.Name)

	masterScope, err := scope.NewMachineScope(e.clusterScope, firstMaster)
	if err != nil {
		return fmt.Errorf("failed to create machine scope for master: %w", err)
	}

	masterConn, err := e.clusterScope.SSHManager.Connect(firstMaster)
	if err != nil {
		return fmt.Errorf("failed to connect to master %s: %w", firstMaster.Name, err)
	}
	masterScope.Connection = masterConn

	masterStorageService := service.NewStorageService(masterScope)
	if err := masterStorageService.InstallNFSProvisioner(); err != nil {
		return fmt.Errorf("failed to install NFS provisioner: %w", err)
	}

	logger.Log.Info("success: [nfs] NFS provisioner installed successfully")

	return nil
}

// phaseMySQL installs MySQL cluster
func (e *Executor) phaseMySQL() error {
	cluster := e.clusterScope.Cluster
	if !cluster.Database.MySQL.Enabled {
		logger.Log.Info("message: [mysql] external MySQL is disabled, using Rainbond built-in")
		return nil
	}

	// MySQL installation is cluster-wide operation
	// Create component service with cluster scope
	componentService := service.NewComponentService(e.clusterScope)

	// Install MySQL
	if err := componentService.InstallMySQL(); err != nil {
		return fmt.Errorf("failed to install MySQL: %w", err)
	}

	logger.Log.Info("success: [mysql] MySQL cluster installed successfully")

	return nil
}

// phaseRainbond installs Rainbond platform
func (e *Executor) phaseRainbond() error {
	// Rainbond installation is cluster-wide operation
	// Create component service with cluster scope
	componentService := service.NewComponentService(e.clusterScope)

	// Install Rainbond
	if err := componentService.InstallRainbond(); err != nil {
		return fmt.Errorf("failed to install Rainbond: %w", err)
	}

	logger.Log.Info("success: [rainbond] Rainbond platform installed successfully")

	return nil
}

// phaseStorageNFS sets up NFS server only
func (e *Executor) phaseStorageNFS() error {
	logger.Log.Info("Setting up NFS server...")

	cluster := e.clusterScope.Cluster
	if !cluster.Storage.NFS.Enabled {
		logger.Log.Warn("NFS is disabled in configuration, skipping")
		return nil
	}

	// Get NFS server host
	nfsHost := cluster.GetNFSServerHost()
	if nfsHost == nil {
		return fmt.Errorf("NFS server host not configured")
	}

	// Prompt user to confirm NFS share directory (for single-node mode)
	if cluster.IsSingleNodeMode() {
		sharePath := cluster.Storage.NFS.SharePath
		fmt.Printf("\n📁 NFS Storage Configuration\n")
		fmt.Printf("   NFS share directory will be created at: %s\n", sharePath)
		fmt.Printf("   This directory will be used for persistent storage in Kubernetes.\n\n")
		fmt.Print("   Continue with this directory? [Y/n]: ")

		var response string
		fmt.Scanln(&response)

		if response == "n" || response == "N" || response == "no" {
			fmt.Println("\n   Installation cancelled.")
			fmt.Println("   Please edit the configuration file to change the NFS share path:")
			fmt.Printf("   Edit 'storage.nfs.sharePath' in %s\n", "cluster.yaml")
			return fmt.Errorf("user cancelled NFS directory creation")
		}
		fmt.Println()
	}

	logger.Log.Step("Setting up NFS server on %s...", nfsHost.Name)

	// Create machine scope
	machineScope, err := scope.NewMachineScope(e.clusterScope, nfsHost)
	if err != nil {
		return fmt.Errorf("failed to create machine scope: %w", err)
	}

	// Connect to host
	conn, err := e.clusterScope.SSHManager.Connect(nfsHost)
	if err != nil {
		return fmt.Errorf("failed to connect to %s: %w", nfsHost.Name, err)
	}
	machineScope.Connection = conn

	// Create storage service
	storageService := service.NewStorageService(machineScope)

	// Setup NFS server
	if err := storageService.SetupNFSServer(); err != nil {
		return fmt.Errorf("failed to setup NFS server on %s: %w", nfsHost.Name, err)
	}

	logger.Log.Success("NFS server setup completed successfully")
	return nil
}

// phaseStorageNFSProvisioner installs NFS provisioner in Kubernetes only
func (e *Executor) phaseStorageNFSProvisioner() error {
	logger.Log.Info("Installing NFS provisioner in Kubernetes...")

	cluster := e.clusterScope.Cluster
	if !cluster.Storage.NFS.Enabled {
		logger.Log.Warn("NFS is disabled in configuration, skipping")
		return nil
	}

	// Install NFS client on all nodes first
	logger.Log.Info("Installing NFS client on all nodes...")
	nfsService := nfs.NewService(cluster, e.clusterScope.SSHManager, e.clusterScope.Options.PackageMode)

	for _, host := range cluster.GetAllHosts() {
		logger.Log.Step("Installing NFS client on %s...", host.Name)
		conn, err := e.clusterScope.SSHManager.Connect(host)
		if err != nil {
			logger.Log.Warnf("Failed to connect to %s: %v (skipping NFS client installation)", host.Name, err)
			continue
		}

		if err := nfsService.InstallClient(conn); err != nil {
			logger.Log.Warnf("Failed to install NFS client on %s: %v (continuing anyway)", host.Name, err)
			// Not fatal - some nodes might already have it installed
		}
	}
	logger.Log.Success("NFS client installation completed")

	// Get first master node to run kubectl commands
	firstMaster := cluster.GetFirstMaster()
	if firstMaster == nil {
		return fmt.Errorf("no master node found")
	}

	logger.Log.Step("Installing NFS provisioner on %s...", firstMaster.Name)

	// Create machine scope
	machineScope, err := scope.NewMachineScope(e.clusterScope, firstMaster)
	if err != nil {
		return fmt.Errorf("failed to create machine scope: %w", err)
	}

	// Connect to host
	conn, err := e.clusterScope.SSHManager.Connect(firstMaster)
	if err != nil {
		return fmt.Errorf("failed to connect to %s: %w", firstMaster.Name, err)
	}
	machineScope.Connection = conn

	// Create storage service
	storageService := service.NewStorageService(machineScope)

	// Install NFS provisioner
	if err := storageService.InstallNFSProvisioner(); err != nil {
		return fmt.Errorf("failed to install NFS provisioner: %w", err)
	}

	logger.Log.Success("NFS provisioner installed successfully")
	return nil
}

// Cleanup cleans up resources
func (e *Executor) Cleanup() error {
	if e.clusterScope.SSHManager != nil {
		return e.clusterScope.SSHManager.Close()
	}
	return nil
}
