package addnode

import (
	"errors"
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/check/architecture"
	"github.com/rainbond/rainbond-offline-installer/internal/optimize"
	"github.com/rainbond/rainbond-offline-installer/internal/rke2"
	"github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// ErrOperationCancelled is returned when a user cancels an interactive
// confirmation prompt (or stdin reaches EOF / read error).
var ErrOperationCancelled = errors.New("operation cancelled by user")

type ExecutionOptions struct {
	SkipConfirm bool
	PackageMode string
}

var (
	detectClusterStatusStep = func(cluster *v1alpha1.Cluster, sshManager scope.SSHManager) (*status.ClusterStatus, error) {
		return status.NewDetector(cluster, sshManager).DetectClusterStatus()
	}
	prepareRKE2ArtifactsStep = func(cluster *v1alpha1.Cluster, packageMode string, multiArch bool) error {
		return rke2.NewService(cluster, packageMode, multiArch).PrepareLocal()
	}
	validateAddNodeArchitectureStep = validateAddNodeArchitecture
	validateAddNodeClockSkewStep    = validateAddNodeClockSkew
	validateAddNodeDiskIOStep       = validateAddNodeDiskIO
	inspectAddNodeAppArmorStep      = inspectAddNodeAppArmor
	validateCalicoVersionStep       = func(cs *scope.ClusterScope) error {
		return rke2.ResolveCalicoVersion(cs.Cluster, cs.SSHManager, true)
	}
	prepareSystemDependenciesStep = PrepareSystemDependencies
	prepareNodesConcurrentlyStep  = PrepareNodesConcurrently
	prepareNodeSystemStep         = PrepareNodeSystem
	installNodeStep               = installRKE2OnNode
	waitNodesReadyStep            = waitForNodesReady
	configureNodesStep            = configureNewNodes
)

// AddAllNodes adds all new nodes to an existing cluster
func AddAllNodes(clusterScope *scope.ClusterScope, skipConfirm bool) error {
	cluster := clusterScope.Cluster

	// Step 1: Detect cluster status
	logger.Log.Info("=== Detecting Cluster Status ===")
	clusterStatus, err := detectClusterStatusStep(cluster, clusterScope.SSHManager)
	if err != nil {
		return fmt.Errorf("failed to detect cluster status: %w", err)
	}

	if !clusterStatus.Exists {
		return fmt.Errorf("cluster does not exist, please run 'roi up' first")
	}

	logger.Log.Success("✓ Cluster detected (Kubernetes %s)", clusterStatus.Version)
	logger.Log.Infof("  Existing nodes: %d", len(clusterStatus.Snapshot().Nodes))

	// Step 2: Calculate node differences
	logAddNodeSection("Calculating Node Differences")
	diff, err := CalculateNodeDiff(cluster, clusterStatus)
	if err != nil {
		return fmt.Errorf("failed to calculate node diff: %w", err)
	}

	if len(diff.NewNodes) == 0 {
		logger.Log.Info("No new nodes to add")
		return nil
	}

	if len(diff.OrphanedNodes) > 0 {
		logger.Log.Warnf("Warning: %d orphaned nodes found in cluster:", len(diff.OrphanedNodes))
		for _, nodeName := range diff.OrphanedNodes {
			logger.Log.Warnf("  - %s (exists in cluster but not in config)", nodeName)
		}
	}

	return AddNodes(clusterScope, diff.NewNodes, clusterStatus, ExecutionOptions{
		SkipConfirm: skipConfirm,
	})
}

func AddNodes(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *status.ClusterStatus, opts ExecutionOptions) error {
	cluster := clusterScope.Cluster

	if len(nodes) == 0 {
		logger.Log.Info("No new nodes to add")
		return nil
	}
	if err := validateCalicoVersionStep(clusterScope); err != nil {
		return err
	}

	logger.Log.Infof("New nodes to add: %d", len(nodes))
	for _, node := range nodes {
		roles := cluster.GetHostRoles(node.Name)
		logger.Log.Infof("  - %s (%s) [%v]", node.Name, node.InternalAddress, roles)
	}

	multiArch := clusterScopeMultiArch(clusterScope)
	logAddNodeSection("Validating Node Architectures")
	if err := validateAddNodeArchitectureStep(clusterScope, nodes, clusterStatus, multiArch); err != nil {
		return fmt.Errorf("failed to validate node architectures: %w", err)
	}
	logAddNodeSection("Validating Node Clocks")
	if err := validateAddNodeClockSkewStep(clusterScope, nodes); err != nil {
		return fmt.Errorf("failed to validate node clocks: %w", err)
	}
	logAddNodeSection("Validating Etcd Disk IO")
	if err := validateAddNodeDiskIOStep(clusterScope, nodes); err != nil {
		return fmt.Errorf("failed to validate node disk IO: %w", err)
	}
	affectedAppArmorNodes, err := inspectAddNodeAppArmorStep(clusterScope, nodes)
	if err != nil {
		return fmt.Errorf("failed to inspect AppArmor compatibility on new nodes: %w", err)
	}
	if len(affectedAppArmorNodes) > 0 {
		fmt.Print(optimize.FormatAppArmorPlanNotice(affectedAppArmorNodes))
	}

	// Step 2.5: Confirmation prompt
	if !opts.SkipConfirm {
		logger.Log.Infof("This will add %d new node(s) to the cluster", len(nodes))
		fmt.Print("Continue with addition? [y/N]: ")

		var response string
		if _, err := fmt.Scanln(&response); err != nil {
			logger.Log.Info("Operation cancelled")
			return ErrOperationCancelled
		}

		response = strings.ToLower(strings.TrimSpace(response))
		if response != "y" && response != "yes" {
			logger.Log.Info("Operation cancelled")
			return ErrOperationCancelled
		}
	}

	// Step 3: Prepare RKE2 artifacts before touching target nodes so offline mode
	// fails fast when the local package set is incomplete.
	logAddNodeSection("Preparing RKE2 Artifacts")
	if err := prepareRKE2ArtifactsStep(cluster, opts.PackageMode, multiArch); err != nil {
		return fmt.Errorf("failed to prepare RKE2 artifacts: %w", err)
	}

	if strings.EqualFold(strings.TrimSpace(opts.PackageMode), "offline") {
		logAddNodeSection("Validating Offline Node Prerequisites")
		if err := validateOfflineExpandPrerequisites(clusterScope, nodes); err != nil {
			return err
		}
	}

	// Step 4: Prepare system dependencies
	logAddNodeSection("Preparing System Dependencies")
	if err := prepareSystemDependenciesStep(clusterScope, nodes); err != nil {
		logger.Log.Warnf("Failed to prepare dependencies: %v (continuing anyway)", err)
	}

	// Step 5: Prepare new nodes (concurrent)
	logAddNodeSection("Preparing New Nodes")
	if len(nodes) > 1 {
		logger.Log.Infof("Preparing %d nodes concurrently...", len(nodes))
		if err := prepareNodesConcurrentlyStep(clusterScope, nodes); err != nil {
			return fmt.Errorf("failed to prepare nodes: %w", err)
		}
	} else {
		for _, node := range nodes {
			if err := prepareNodeSystemStep(clusterScope, node); err != nil {
				return fmt.Errorf("failed to prepare node %s: %w", node.Name, err)
			}
		}
	}

	// Step 6: Install RKE2 on new nodes sequentially to keep terminal output grouped per node
	logAddNodeSection("Installing RKE2")
	nodeSummaries := make([]NodeSummary, 0, len(nodes))
	for i, node := range nodes {
		logAddNodeNodePhase(node.Name, i+1, len(nodes), "Installing RKE2")
		if err := installNodeStep(clusterScope, node, clusterStatus, opts.PackageMode); err != nil {
			nodeSummaries = append(nodeSummaries, NodeSummary{
				Name:   node.Name,
				Status: "failed",
				Stage:  "install rke2",
			})
			logger.Log.Info(renderAddNodeSummary("Add node summary", nodeSummaries))
			return fmt.Errorf("failed to install RKE2 on %s: %w", node.Name, err)
		}
		nodeSummaries = append(nodeSummaries, NodeSummary{
			Name:   node.Name,
			Status: "success",
			Stage:  "install rke2",
		})
	}

	// Step 7: Wait for nodes to be ready
	logAddNodeSection("Waiting for Nodes to be Ready")
	if err := waitNodesReadyStep(clusterScope, nodes, clusterStatus); err != nil {
		for i := range nodeSummaries {
			if nodeSummaries[i].Status == "success" {
				nodeSummaries[i].Stage = "ready"
			}
		}
		logger.Log.Info(renderAddNodeSummary("Add node summary", nodeSummaries))
		return fmt.Errorf("nodes failed to become ready: %w", err)
	}

	// Step 8: Configure new nodes (labels, etc)
	logAddNodeSection("Configuring New Nodes")
	if err := configureNodesStep(clusterScope, nodes, clusterStatus); err != nil {
		logger.Log.Warnf("Failed to configure nodes: %v", err)
	}

	for i := range nodeSummaries {
		nodeSummaries[i].Stage = ""
	}
	logger.Log.Info(renderAddNodeSummary("Add node summary", nodeSummaries))
	logger.Log.Success("✓ Successfully added %d nodes to cluster", len(nodes))

	return nil
}

func clusterScopeMultiArch(clusterScope *scope.ClusterScope) bool {
	return clusterScope != nil && clusterScope.Options != nil && clusterScope.Options.MultiArch
}

func validateAddNodeArchitecture(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *status.ClusterStatus, multiArch ...bool) error {
	if clusterScope == nil || clusterScope.Cluster == nil {
		return fmt.Errorf("cluster scope is required")
	}
	if clusterStatus == nil {
		return fmt.Errorf("live cluster status is required")
	}

	facts := make([]architecture.NodeFact, 0, len(nodes)+len(clusterStatus.Nodes))
	for _, node := range clusterStatus.Snapshot().Nodes {
		if !node.Registered {
			continue
		}
		if strings.TrimSpace(node.Architecture) == "" {
			return fmt.Errorf("registered node %s has unknown architecture", node.Name)
		}
		facts = append(facts, architecture.NodeFact{Name: node.Name, Arch: node.Architecture})
	}

	for _, host := range nodes {
		if host == nil {
			return fmt.Errorf("new node configuration is nil")
		}
		conn, err := clusterScope.SSHManager.Connect(host)
		if err != nil {
			return fmt.Errorf("failed to connect to new node %s for architecture detection: %w", host.Name, err)
		}
		stdout, stderr, err := conn.RunCommand("uname -m")
		if err != nil {
			return fmt.Errorf("failed to detect architecture on new node %s: %s: %w", host.Name, strings.TrimSpace(stderr), err)
		}
		arch, err := architecture.Normalize(stdout)
		if err != nil {
			return fmt.Errorf("new node %s: %w", host.Name, err)
		}
		facts = append(facts, architecture.NodeFact{Name: host.Name, Arch: arch})
	}

	enabled := clusterScopeMultiArch(clusterScope)
	if len(multiArch) > 0 {
		enabled = multiArch[0]
	}
	return architecture.Validate(facts, enabled)
}

func logAddNodeSection(title string) {
	logger.Log.Infof("[add-nodes] %s", title)
	logger.Log.Info(strings.Repeat("-", 50))
}

func logAddNodeNodePhase(nodeName string, current, total int, title string) {
	logger.Log.Infof("[%s][%d/%d] %s", nodeName, current, total, title)
	logger.Log.Info(strings.Repeat("-", 50))
}

// installRKE2OnNode installs RKE2 on a node and joins it to the cluster
func installRKE2OnNode(clusterScope *scope.ClusterScope, host *v1alpha1.HostConfig, clusterStatus *status.ClusterStatus, packageMode string) error {
	cluster := clusterScope.Cluster

	// Determine node type based on roles
	roles := cluster.GetHostRoles(host.Name)
	hasMaster := false
	hasEtcd := false
	hasWorker := false

	for _, role := range roles {
		if role == "master" {
			hasMaster = true
		}
		if role == "etcd" {
			hasEtcd = true
		}
		if role == "worker" {
			hasWorker = true
		}
	}

	// Determine node type
	// Priority: master+etcd > etcd-only > master-only > worker
	if hasMaster && hasEtcd {
		// Full server node (master + etcd)
		logger.Log.Infof("Installing RKE2 server (master+etcd) on: %s", host.Name)
		return installMasterNode(clusterScope, host, clusterStatus, packageMode)
	} else if hasEtcd && !hasMaster {
		// Etcd-only node
		logger.Log.Infof("Installing RKE2 server (etcd-only) on: %s", host.Name)
		return installEtcdNode(clusterScope, host, clusterStatus, packageMode)
	} else if hasMaster && !hasEtcd {
		// Master-only node (control-plane only, no etcd)
		logger.Log.Infof("Installing RKE2 server (control-plane-only) on: %s", host.Name)
		return installMasterNode(clusterScope, host, clusterStatus, packageMode)
	} else if hasWorker {
		// Worker node
		logger.Log.Infof("Installing RKE2 agent (worker) on: %s", host.Name)
		return installWorkerNode(clusterScope, host, clusterStatus, packageMode)
	} else {
		return fmt.Errorf("node %s has no valid role (master, etcd, or worker)", host.Name)
	}
}

// determineNodeType determines the node type based on roles
func determineNodeType(cluster *v1alpha1.Cluster, nodeName string) string {
	if cluster.HasRole(nodeName, "etcd") || cluster.HasRole(nodeName, "master") {
		return "server"
	}
	return "agent"
}
