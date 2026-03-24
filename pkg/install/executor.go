package install

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/optimize"
	"github.com/rainbond/rainbond-offline-installer/internal/storage/nfs"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"github.com/rainbond/rainbond-offline-installer/pkg/service"
)

// Executor orchestrates the installation process
type Executor struct {
	clusterScope *scope.ClusterScope
	mode         InstallMode
	packageMode  PackageMode // online, offline, auto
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

	// Detect package mode (online/offline)
	packageMode := DetectPackageMode(cluster)

	// Validate package mode
	if err := ValidatePackageMode(packageMode, cluster); err != nil {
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
	case "check":
		return e.phaseCheck()
	case "lvm":
		return e.phaseLVM()
	case "optimize":
		return e.phaseOptimize()
	case "rke2":
		return e.phaseRKE2()
	case "nfs":
		return e.phaseNFS()
	case "mysql":
		return e.phaseMySQL()
	// TODO: Harbor installation - to be implemented later
	// case "harbor":
	// 	return e.phaseHarbor()
	case "rainbond":
		return e.phaseRainbond()
	// Storage-specific phases
	case "storage-lvm":
		return e.phaseStorageLVM()
	case "storage-nfs":
		return e.phaseStorageNFS()
	case "storage-nfs-provisioner":
		return e.phaseStorageNFSProvisioner()
	default:
		return fmt.Errorf("unknown phase: %s", phase)
	}
}

// phaseCheck performs environment checks (basic or production based on mode)
func (e *Executor) phaseCheck() error {
	mode := e.clusterScope.Options.Mode

	// Determine check level based on mode
	if mode == ModeSingleNode {
		// Single-node mode: only basic checks
		logger.Log.Info("Performing basic environment checks (single-node mode)...")
		return e.performBasicCheck()
	}

	// Production mode: run both basic and production checks
	logger.Log.Info("Performing comprehensive environment checks (production mode)...")

	// 1. Basic checks
	if err := e.performBasicCheck(); err != nil {
		return fmt.Errorf("basic checks failed: %w", err)
	}

	// 2. Production checks (unless explicitly skipped)
	if !e.clusterScope.Options.SkipProductionCheck {
		if err := e.performProductionCheck(); err != nil {
			return fmt.Errorf("production checks failed: %w", err)
		}
	} else {
		logger.Log.Warn("Skipping production checks (--skip-production-check)")
	}

	return nil
}

// performBasicCheck performs basic connectivity and environment checks
func (e *Executor) performBasicCheck() error {
	// For single-node mode, run comprehensive basic checks
	if e.mode == ModeSingleNode {
		logger.Log.Step("Running comprehensive basic checks...")

		// Create single-node check service
		checkService := service.NewSingleNodeCheckService(e.clusterScope)

		// Run checks
		if err := checkService.Install(); err != nil {
			return fmt.Errorf("basic checks failed: %w", err)
		}

		logger.Log.Success("Basic checks passed")
		return nil
	}

	// For multi-node mode, just do connectivity checks
	logger.Log.Step("Running basic connectivity checks...")

	// Connect to all hosts
	for _, host := range e.clusterScope.Cluster.Hosts {
		logger.Log.SubStep("Connecting to %s (%s)...", host.Name, host.Address)

		conn, err := e.clusterScope.SSHManager.Connect(&host)
		if err != nil {
			logger.Log.Failure("Failed to connect to %s", host.Name)
			return fmt.Errorf("failed to connect to %s: %w", host.Name, err)
		}

		// Test connection
		if !conn.IsAlive() {
			logger.Log.Failure("Connection to %s is not alive", host.Name)
			return fmt.Errorf("connection to %s is not alive", host.Name)
		}

		logger.Log.SubStep("✓ %s connected successfully", host.Name)
	}

	logger.Log.Success("Basic checks passed")
	return nil
}

// performProductionCheck performs comprehensive production environment checks
func (e *Executor) performProductionCheck() error {
	logger.Log.Step("Running production environment checks...")

	// Create production check service
	checkService := service.NewProductionCheckService(e.clusterScope)

	// Run production checks
	if err := checkService.Install(); err != nil {
		return fmt.Errorf("production checks failed: %w", err)
	}

	logger.Log.Success("Production checks passed")
	return nil
}

// phaseLVM configures LVM storage
func (e *Executor) phaseLVM() error {
	logger.Log.Info("Configuring LVM storage...")

	cluster := e.clusterScope.Cluster
	if !cluster.Storage.LVM.Enabled {
		logger.Log.Step("LVM is disabled, skipping")
		return nil
	}

	// Process all hosts (LVM auto-config applies to all hosts)
	for i := range cluster.Hosts {
		host := &cluster.Hosts[i]
		logger.Log.Step("Configuring LVM on %s...", host.Name)

		// Create machine scope
		machineScope, err := scope.NewMachineScope(e.clusterScope, host)
		if err != nil {
			return fmt.Errorf("failed to create machine scope: %w", err)
		}

		// Connect to host
		conn, err := e.clusterScope.SSHManager.Connect(host)
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", host.Name, err)
		}
		machineScope.Connection = conn

		// Create storage service
		storageService := service.NewStorageService(machineScope)

		// Configure LVM using auto-config
		if err := storageService.ConfigureLVM(); err != nil {
			return fmt.Errorf("failed to configure LVM on %s: %w", host.Name, err)
		}

		logger.Log.SubStep("LVM auto-configuration completed on %s", host.Name)
	}

	return nil
}

// phaseOptimize performs system optimization
func (e *Executor) phaseOptimize() error {
	if e.clusterScope.Options.SkipSystemOptimization {
		logger.Log.Warn("Skipping system optimization (--skip-optimize)")
		return nil
	}

	logger.Log.Info("Performing system optimization...")

	// Create optimize service
	optimizeService := optimize.NewService(e.clusterScope.Cluster, e.clusterScope.SSHManager)

	// Run optimization on all hosts
	if err := optimizeService.OptimizeAll(); err != nil {
		return fmt.Errorf("system optimization failed: %w", err)
	}

	return nil
}

// phaseRKE2 installs RKE2 Kubernetes
func (e *Executor) phaseRKE2() error {
	logger.Log.Info("Installing RKE2 Kubernetes...")

	// RKE2 installation is cluster-wide, not per-machine
	// So we use a different approach - call RKE2 installer directly with cluster config

	// Get first master to create kubernetes service
	firstMaster := e.clusterScope.Cluster.GetFirstMaster()
	if firstMaster == nil {
		return fmt.Errorf("no master node found for RKE2 installation")
	}

	// Create machine scope for first master
	machineScope, err := scope.NewMachineScope(e.clusterScope, firstMaster)
	if err != nil {
		return fmt.Errorf("failed to create machine scope: %w", err)
	}

	// Connect to first master
	conn, err := e.clusterScope.SSHManager.Connect(firstMaster)
	if err != nil {
		return fmt.Errorf("failed to connect to first master: %w", err)
	}
	machineScope.Connection = conn

	// Create Kubernetes service
	k8sService := service.NewKubernetesService(machineScope)

	// Install RKE2 (this handles all nodes)
	logger.Log.Step("Installing RKE2 cluster...")
	if err := k8sService.InstallRKE2(); err != nil {
		return fmt.Errorf("failed to install RKE2: %w", err)
	}

	logger.Log.Success("RKE2 cluster installed successfully")

	return nil
}

// phaseNFS sets up NFS storage
func (e *Executor) phaseNFS() error {
	logger.Log.Info("Setting up NFS storage...")

	cluster := e.clusterScope.Cluster
	if !cluster.Storage.NFS.Enabled {
		logger.Log.Step("NFS is disabled, skipping")
		return nil
	}

	if cluster.Storage.NFS.IsExternalNFS() {
		// External NFS mode: skip server installation, use external NAS directly
		logger.Log.Infof("Using external NFS server: %s:%s", cluster.Storage.NFS.Server, cluster.Storage.NFS.SharePath)
	} else {
		// Internal NFS mode: install NFS server on designated node
		// Get NFS server host
		nfsHost := cluster.GetNFSServerHost()
		if nfsHost == nil {
			return fmt.Errorf("NFS is enabled but no NFS server configured")
		}

		logger.Log.Step("Setting up NFS server on %s...", nfsHost.Name)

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

		logger.Log.Success("NFS server configured")
	}

	// Install NFS client on all nodes first
	logger.Log.Info("Installing NFS client on all nodes...")
	nfsService := nfs.NewService(cluster, e.clusterScope.SSHManager)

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

	// Install NFS provisioner in Kubernetes
	// Connect to first master to install NFS provisioner
	firstMaster := cluster.GetFirstMaster()
	if firstMaster == nil {
		return fmt.Errorf("no master node found for NFS provisioner installation")
	}

	logger.Log.Step("Installing NFS provisioner on %s...", firstMaster.Name)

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

	logger.Log.Success("NFS provisioner installed successfully")

	return nil
}

// phaseMySQL installs MySQL cluster
func (e *Executor) phaseMySQL() error {
	logger.Log.Info("Installing MySQL cluster...")

	cluster := e.clusterScope.Cluster
	if !cluster.Database.MySQL.Enabled {
		logger.Log.Step("External MySQL is disabled, using Rainbond built-in")
		return nil
	}

	// MySQL installation is cluster-wide operation
	// Create component service with cluster scope
	componentService := service.NewComponentService(e.clusterScope)

	// Install MySQL
	if err := componentService.InstallMySQL(); err != nil {
		return fmt.Errorf("failed to install MySQL: %w", err)
	}

	logger.Log.Success("MySQL cluster installed successfully")

	return nil
}

// phaseHarbor installs Harbor registry
func (e *Executor) phaseHarbor() error {
	logger.Log.Info("Installing Harbor registry...")

	cluster := e.clusterScope.Cluster
	if !cluster.Registry.Harbor.Enabled {
		logger.Log.Step("Harbor is disabled, using Rainbond built-in")
		return nil
	}

	// Create component service
	componentService := service.NewComponentService(e.clusterScope)

	// Install Harbor only (using standalone Docker Compose deployment)
	if err := componentService.InstallHarborStandalone(); err != nil {
		return fmt.Errorf("failed to install Harbor: %w", err)
	}

	logger.Log.Success("Harbor registry installed successfully")

	return nil
}

// phaseRainbond installs Rainbond platform
func (e *Executor) phaseRainbond() error {
	logger.Log.Info("Installing Rainbond platform...")

	// Rainbond installation is cluster-wide operation
	// Create component service with cluster scope
	componentService := service.NewComponentService(e.clusterScope)

	// Install Rainbond
	if err := componentService.InstallRainbond(); err != nil {
		return fmt.Errorf("failed to install Rainbond: %w", err)
	}

	logger.Log.Success("Rainbond platform installed successfully")

	return nil
}

// phaseStorageLVM configures LVM storage only
func (e *Executor) phaseStorageLVM() error {
	logger.Log.Info("Configuring LVM storage...")

	cluster := e.clusterScope.Cluster
	if !cluster.Storage.LVM.Enabled {
		logger.Log.Warn("LVM is disabled in configuration, skipping")
		return nil
	}

	// Process all hosts (LVM auto-config applies to all hosts)
	for i := range cluster.Hosts {
		host := &cluster.Hosts[i]
		logger.Log.Step("Configuring LVM on %s...", host.Name)

		// Create machine scope
		machineScope, err := scope.NewMachineScope(e.clusterScope, host)
		if err != nil {
			return fmt.Errorf("failed to create machine scope: %w", err)
		}

		// Connect to host
		conn, err := e.clusterScope.SSHManager.Connect(host)
		if err != nil {
			return fmt.Errorf("failed to connect to %s: %w", host.Name, err)
		}
		machineScope.Connection = conn

		// Create storage service
		storageService := service.NewStorageService(machineScope)

		// Configure LVM using auto-config
		if err := storageService.ConfigureLVM(); err != nil {
			return fmt.Errorf("failed to configure LVM on %s: %w", host.Name, err)
		}

		logger.Log.SubStep("LVM auto-configuration completed on %s", host.Name)
	}

	logger.Log.Success("LVM storage configured successfully")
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
	nfsService := nfs.NewService(cluster, e.clusterScope.SSHManager)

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
