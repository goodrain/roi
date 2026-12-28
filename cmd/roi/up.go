package roi

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rainbond/rainbond-offline-installer/internal/optimize"
	"github.com/rainbond/rainbond-offline-installer/pkg/cluster/addnode"
	clusterstatus "github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	deletenode "github.com/rainbond/rainbond-offline-installer/pkg/delete/node"
	"github.com/rainbond/rainbond-offline-installer/pkg/install"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/options"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"github.com/rainbond/rainbond-offline-installer/pkg/telemetry"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

var (
	// Configuration file
	upConfig string

	// Planner options
	upAddNodes   string
	upPruneNodes string

	// Phase execution flags
	upPhasePrepare bool
	upStages       string

	// Installation options
	// Single-node mode flag
	upSingleMode bool
	upMultiArch  bool

	// Package mode flag
	upPackageMode string
)

var upStageOrder = []string{"rke2", "nfs", "mysql", "rainbond"}

var (
	enterpriseIDExistingCluster = func() bool {
		_, err := os.Stat("/etc/rancher/rke2/rke2.yaml")
		return err == nil
	}
	detectLiveClusterStatus = func(clusterScope *scope.ClusterScope) (*clusterstatus.ClusterStatus, error) {
		return clusterstatus.NewDetector(clusterScope.Cluster, clusterScope.SSHManager).DetectClusterStatus()
	}
	executeAddNodeTargets = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *clusterstatus.ClusterStatus, packageMode install.PackageMode) error {
		return addnode.AddNodes(clusterScope, nodes, clusterStatus, addnode.ExecutionOptions{
			PackageMode: string(packageMode),
		})
	}
	executePruneNodeTargets = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
		for _, node := range nodes {
			if err := deletenode.DeleteNode(clusterScope, node.Name); err != nil {
				return err
			}
		}
		return nil
	}
)

// NewUpCommand creates the 'roi up' command for cluster installation
func NewUpCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "up",
		Short:        "Install Rainbond cluster",
		SilenceUsage: true,
		Long: `Install Rainbond cluster from configuration file.

Configuration File:
  A cluster.yaml configuration file is required for installation.
  Use --single flag for quick single-node installation with auto-generated config.

  Default configuration file: ./cluster.yaml

  Examples:
    roi up                    # Install using cluster.yaml (required)
    roi up -f production.yaml # Use custom config file
    roi up --single           # Single-node installation (auto-generate config)

Prepare Phase:
  Environment preparation is built into installation and runs automatically
  before component deployment.

Phase Execution:
  Execute specific installation phases independently.

  Examples:
    roi up --stage rke2             # Only install RKE2
    roi up --stage rke2,nfs         # Install RKE2 and NFS
    roi up --stage rainbond,rke2    # Still runs as prepare -> rke2 -> rainbond

  Available phases:
    rke2       : RKE2 Kubernetes installation
    nfs        : NFS storage setup
    mysql      : MySQL cluster installation
    rainbond   : Rainbond platform installation

  Note:
    prepare is not part of --stage. When --stage is specified, ROI still runs
    prepare first, then executes the selected stages in the fixed order above.

Requirements:
  - Run ROI locally as root, or start it with sudo
  - Remote hosts may use sudo users; hosts.password authenticates both SSH and sudo
  - Each Kubernetes node: minimum 3 CPU cores / 6 GiB RAM; recommended 4 cores / 8 GiB
  - Below minimum blocks installation; below recommended warns and continues
  - More than 20 GiB free on each RKE2, Rainbond, and managed NFS filesystem`,
		RunE: runUp,
	}
	cmd.Flags().SortFlags = false

	// Configuration file
	cmd.Flags().StringVarP(&upConfig, "file", "f", "cluster.yaml", "Cluster configuration file")

	// Phase execution flags
	cmd.Flags().BoolVar(&upPhasePrepare, "prepare", false, "Execute prepare phase only")
	cmd.Flags().StringVar(&upStages, "stage", "", "Comma-separated stages to execute: rke2,nfs,mysql,rainbond")
	_ = cmd.Flags().MarkHidden("prepare")

	// Single-node mode
	cmd.Flags().BoolVar(&upSingleMode, "single", false, "Single-node installation mode (auto-generate configuration)")
	cmd.Flags().BoolVar(&upMultiArch, "multiarch", false, "Enable heterogeneous amd64 and arm64 node installation")
	cmd.Flags().StringVar(&upPackageMode, "mode", "online", "Package mode for roi up (online or offline)")
	cmd.Flags().StringVar(&upAddNodes, "add-nodes", "", "Comma-separated nodes to add to the live cluster")
	cmd.Flags().StringVar(&upPruneNodes, "prune-nodes", "", "Comma-separated worker nodes to prune from the live cluster")

	return cmd
}

func parseNodeList(raw string) []string {
	if raw == "" {
		return nil
	}

	nodes := make([]string, 0)
	for _, item := range strings.Split(raw, ",") {
		node := strings.TrimSpace(item)
		if node == "" {
			continue
		}
		nodes = append(nodes, node)
	}

	return nodes
}

func parsePruneNodes(raw string) []string {
	return parseNodeList(raw)
}

func explainPruneConfigLoadError(err error, pruneTargets []string) error {
	if err == nil || len(pruneTargets) == 0 {
		return err
	}
	return fmt.Errorf("%w\nfor --prune-nodes, keep %s in both hosts and roleGroups; ROI needs the host SSH credentials and automatically removes successfully pruned nodes from cluster.yaml", err, strings.Join(pruneTargets, ","))
}

func validateLifecycleFlags() error {
	if upMultiArch && upSingleMode {
		return fmt.Errorf("--multiarch cannot be combined with --single")
	}

	addTargets := parseNodeList(upAddNodes)
	pruneTargets := parsePruneNodes(upPruneNodes)

	if (len(addTargets) > 0 || len(pruneTargets) > 0) && strings.TrimSpace(upStages) != "" {
		return fmt.Errorf("lifecycle flags cannot be combined with --stage")
	}
	if (len(addTargets) > 0 || len(pruneTargets) > 0) && upSingleMode {
		return fmt.Errorf("lifecycle flags cannot be combined with --single")
	}
	return nil
}

func buildUpInstallOptions(mode install.InstallMode, packageMode install.PackageMode) *options.InstallOptions {
	return &options.InstallOptions{
		Mode:        options.InstallMode(mode),
		PackageMode: string(packageMode),
		MultiArch:   upMultiArch,
		ConfigPath:  upConfig,
		Verbose:     debug,
	}
}

func newUpClusterScope(cluster *v1alpha1.Cluster, mode install.InstallMode, packageMode install.PackageMode) (*scope.ClusterScope, error) {
	clusterScope, err := scope.NewClusterScope(cluster, buildUpInstallOptions(mode, packageMode))
	if err != nil {
		return nil, err
	}
	clusterScope.SSHManager = scope.NewSSHManager()
	clusterScope.FileManager = scope.NewFileManager()
	return clusterScope, nil
}

func buildConfigDiff(diff *addnode.NodeDiff) *install.ConfigDiff {
	if diff == nil {
		return &install.ConfigDiff{}
	}
	return &install.ConfigDiff{
		NewNodes:      diff.NewNodeNames(),
		ExistingNodes: diff.ExistingNodeNames(),
		RemovedNodes:  diff.RemovedNodeNames(),
	}
}

func buildNodeLifecyclePlan(clusterStatus *clusterstatus.ClusterStatus, diff *addnode.NodeDiff) *install.ExecutionPlan {
	snapshot := &clusterstatus.ClusterSnapshot{
		Nodes: map[string]clusterstatus.LiveNode{},
	}
	if clusterStatus != nil {
		snapshot = clusterStatus.Snapshot()
	}
	return install.BuildExecutionPlan(snapshot, buildConfigDiff(diff), parseNodeList(upAddNodes), parsePruneNodes(upPruneNodes))
}

func planActionNodes(plan *install.ExecutionPlan, action string) []string {
	seen := make(map[string]struct{})
	nodes := make([]string, 0)

	if plan != nil {
		for _, item := range plan.Items {
			if item.Action != action {
				continue
			}
			for _, node := range item.Nodes {
				if node == "" {
					continue
				}
				if _, ok := seen[node]; ok {
					continue
				}
				seen[node] = struct{}{}
				nodes = append(nodes, node)
			}
		}
	}

	if len(nodes) == 0 {
		var fallback []string
		switch action {
		case "expand":
			fallback = parseNodeList(upAddNodes)
		case "prune":
			fallback = parsePruneNodes(upPruneNodes)
		}
		for _, node := range fallback {
			if node == "" {
				continue
			}
			if _, ok := seen[node]; ok {
				continue
			}
			seen[node] = struct{}{}
			nodes = append(nodes, node)
		}
	}

	return nodes
}

func renderLifecycleBlocker(plan *install.ExecutionPlan, diff *addnode.NodeDiff) error {
	lines := make([]string, 0, len(plan.Blockers)+4)
	lines = append(lines, plan.Blockers...)

	if len(parseNodeList(upAddNodes)) == 0 && diff != nil && len(diff.NewNodes) > 0 {
		lines = append(lines,
			fmt.Sprintf("detected new nodes in cluster.yaml: %s", strings.Join(diff.NewNodeNames(), ",")),
			fmt.Sprintf("rerun with: roi up --add-nodes %s", strings.Join(diff.NewNodeNames(), ",")),
		)
	}
	if len(parsePruneNodes(upPruneNodes)) == 0 && diff != nil && len(diff.RemovedNodeNames()) > 0 {
		lines = append(lines,
			fmt.Sprintf("detected removed worker nodes in cluster.yaml: %s", strings.Join(diff.RemovedNodeNames(), ",")),
			"keep removed nodes in cluster.yaml hosts so roi can reuse their SSH credentials; successful prune automatically cleans hosts and roleGroups",
			fmt.Sprintf("rerun with: roi up --prune-nodes %s", strings.Join(diff.RemovedNodeNames(), ",")),
		)
	}

	return errors.New(strings.Join(lines, "\n"))
}

func executeNodeLifecyclePlan(clusterScope *scope.ClusterScope, plan *install.ExecutionPlan, clusterStatus *clusterstatus.ClusterStatus, diff *addnode.NodeDiff, packageMode install.PackageMode, configPath string) error {
	if clusterScope == nil || plan == nil || clusterStatus == nil {
		return fmt.Errorf("node lifecycle context is incomplete")
	}

	fmt.Printf("📦 Lifecycle mode: %s\n", plan.Mode)

	switch plan.Mode {
	case install.PlanExpand:
		targets, err := addnode.SelectTargetNodes(clusterScope.Cluster, diff, planActionNodes(plan, "expand"))
		if err != nil {
			return err
		}
		if err := executeAddNodeTargets(clusterScope, targets, clusterStatus, packageMode); err != nil {
			if errors.Is(err, addnode.ErrOperationCancelled) {
				return nil
			}
			return err
		}
		return nil
	case install.PlanPrune:
		targets, err := addnode.SelectPruneTargets(clusterScope.Cluster, clusterStatus.Snapshot(), planActionNodes(plan, "prune"))
		if err != nil {
			return err
		}
		return executePruneTargets(clusterScope, targets, configPath)
	case install.PlanMixed:
		addTargets, err := addnode.SelectTargetNodes(clusterScope.Cluster, diff, planActionNodes(plan, "expand"))
		if err != nil {
			return err
		}
		if err := executeAddNodeTargets(clusterScope, addTargets, clusterStatus, packageMode); err != nil {
			if errors.Is(err, addnode.ErrOperationCancelled) {
				fmt.Println("Mixed lifecycle plan cancelled because node addition was cancelled; skipping node pruning.")
				return nil
			}
			return err
		}

		pruneTargets, err := addnode.SelectPruneTargets(clusterScope.Cluster, clusterStatus.Snapshot(), planActionNodes(plan, "prune"))
		if err != nil {
			return err
		}
		return executePruneTargets(clusterScope, pruneTargets, configPath)
	default:
		return nil
	}
}

func runUp(cmd *cobra.Command, args []string) error {
	// Print Rainbond ASCII art banner
	printRainbondBanner()
	fmt.Println()

	if err := validateLifecycleFlags(); err != nil {
		return err
	}

	var cluster *v1alpha1.Cluster
	var mode install.InstallMode
	var err error

	// Handle single-node mode
	if upSingleMode {
		// Single-node mode: generate configuration automatically
		fmt.Println("📝 Single-node installation mode")
		fmt.Println("📝 Generating single-node configuration...")
		fmt.Println()

		cluster, err = generateAndSaveConfig(upConfig)
		if err != nil {
			return fmt.Errorf("failed to generate configuration: %w", err)
		}

		fmt.Printf("✓ Configuration file generated: %s\n\n", upConfig)
		fmt.Println("You can edit the configuration file and re-run 'roi up' to customize your installation.")
		fmt.Println()

		// Ask user if they want to continue
		fmt.Print("Continue with the generated configuration? [y/N]: ")
		var response string
		fmt.Scanln(&response)
		if response != "y" && response != "Y" && response != "yes" {
			fmt.Println("Installation cancelled. Please edit the configuration file and re-run 'roi up'.")
			return nil
		}
		fmt.Println()
	} else {
		// Normal mode: configuration file is required
		if _, err := os.Stat(upConfig); os.IsNotExist(err) {
			fmt.Printf("❌ Configuration file '%s' not found\n\n", upConfig)
			fmt.Println("Please create a cluster.yaml configuration file or use --single for single-node installation.")
			fmt.Println()
			fmt.Println("Usage:")
			fmt.Println("  roi up                    # Install using cluster.yaml")
			fmt.Println("  roi up -f config.yaml     # Install using custom config file")
			fmt.Println()
			return fmt.Errorf("configuration file required")
		}

		// Load existing configuration file
		cluster, mode, err = loadClusterConfig()
		if err != nil {
			return explainPruneConfigLoadError(err, parsePruneNodes(upPruneNodes))
		}
	}

	// Determine installation mode from cluster configuration
	mode = install.DetermineMode(cluster)

	if _, err := ensureEnterpriseID(cluster, upConfig); err != nil {
		return err
	}

	bootstrapNode, err := validateBootstrapExecution(cluster)
	if err != nil {
		return err
	}

	packageMode, err := resolveUpPackageMode()
	if err != nil {
		return err
	}

	var appArmorAffectedHosts []string
	var appArmorProbeWarnings []string
	if !upSingleMode {
		clusterScope, err := newUpClusterScope(cluster, mode, packageMode)
		if err != nil {
			return fmt.Errorf("failed to create cluster scope: %w", err)
		}
		defer clusterScope.SSHManager.Close()

		clusterStatus, err := detectLiveClusterStatus(clusterScope)
		if err != nil {
			if affected, _ := detectAffectedAppArmorHosts(cluster, clusterScope.SSHManager); len(affected) > 0 {
				return fmt.Errorf("failed to detect cluster status: %w\n\n%s", err, optimize.AppArmorManualRecoveryHint(affected))
			}
			return fmt.Errorf("failed to detect cluster status: %w", err)
		}

		diff := &addnode.NodeDiff{}
		if clusterStatus.Exists {
			diff, err = addnode.CalculateNodeDiff(cluster, clusterStatus)
			if err != nil {
				return fmt.Errorf("failed to calculate node diff: %w", err)
			}
		}

		plan := buildNodeLifecyclePlan(clusterStatus, diff)
		if plan.Mode == install.PlanBlocked {
			return renderLifecycleBlocker(plan, diff)
		}
		if plan.Mode == install.PlanExpand || plan.Mode == install.PlanPrune || plan.Mode == install.PlanMixed {
			return executeNodeLifecyclePlan(clusterScope, plan, clusterStatus, diff, packageMode, upConfig)
		}
		appArmorAffectedHosts, appArmorProbeWarnings = detectAffectedAppArmorHosts(cluster, clusterScope.SSHManager)
	} else {
		appArmorAffectedHosts = detectLocalAffectedAppArmorHosts(cluster)
	}

	// Determine which phases to execute
	phases, err := determinePhases(mode, cluster)
	if err != nil {
		return err
	}
	if len(phases) == 0 {
		return fmt.Errorf("no phases to execute")
	}

	phaseControl := &options.PhaseControl{
		Enabled:         phases,
		ExplicitPrepare: upPhasePrepare,
	}

	// Display installation plan
	displayInstallationPlan(cluster, mode, phases, bootstrapNode)
	if optimize.ShouldManageAppArmorForPhaseControl(phaseControl) {
		if len(appArmorAffectedHosts) > 0 {
			fmt.Print(optimize.FormatAppArmorPlanNotice(appArmorAffectedHosts))
		}
		for _, warn := range appArmorProbeWarnings {
			fmt.Printf("⚠️  AppArmor pre-plan check notice: %s\n", warn)
		}
		if len(appArmorProbeWarnings) > 0 {
			fmt.Println()
		}
	}

	// Confirm installation
	if !confirmInstallation() {
		fmt.Println("Installation cancelled.")
		return nil
	}

	// Execute installation
	fmt.Println("\n🔧 Starting installation...")
	if len(cluster.Hosts) == 1 {
		fmt.Println("Mode: Single-node")
	} else {
		fmt.Println("Mode: Multi-node cluster")
	}
	fmt.Println()

	opts := buildUpInstallOptions(mode, packageMode)
	opts.PhaseControl = phaseControl

	executor, err := install.NewExecutor(cluster, opts)
	if err != nil {
		return fmt.Errorf("failed to create executor: %w", err)
	}
	defer executor.Cleanup()

	reporter := newInstallTelemetry(cluster, mode, packageMode, bootstrapNode)
	reporter.StartInstall()
	logger.Log.AddHook(newTelemetryLogHook(reporter))

	// Execute selected phases
	if err := executePhases(executor, phases, reporter); err != nil {
		reporter.FailInstall(err)
		flushTelemetry(reporter)
		return fmt.Errorf("installation failed: %w", err)
	}
	reporter.CompleteInstall()
	flushTelemetry(reporter)

	if shouldShowSuccessMessage(phases) {
		showSuccessMessage(cluster, mode)
	}

	return nil
}

func resolveUpPackageMode() (install.PackageMode, error) {
	mode := strings.TrimSpace(strings.ToLower(upPackageMode))
	if mode == "" {
		return install.PackageModeOnline, nil
	}

	switch install.PackageMode(mode) {
	case install.PackageModeOnline, install.PackageModeOffline:
		return install.PackageMode(mode), nil
	default:
		return "", fmt.Errorf("invalid --mode %q (must be online or offline)", upPackageMode)
	}
}

func ensureEnterpriseID(cluster *v1alpha1.Cluster, configPath string) (string, error) {
	if cluster == nil {
		return "", fmt.Errorf("cluster configuration is nil")
	}

	configEID := strings.TrimSpace(cluster.ROI.EnterpriseID)
	if configPath != "" {
		stateEID, err := readEnterpriseIDState(configPath)
		if err != nil {
			return "", err
		}
		if stateEID != "" {
			cluster.ROI.EnterpriseID = stateEID
			if configEID != stateEID {
				if err := persistEnterpriseID(configPath, stateEID); err != nil {
					return "", fmt.Errorf("failed to persist enterprise ID to %s: %w", configPath, err)
				}
			}
			return stateEID, nil
		}
		if configEID != "" {
			cluster.ROI.EnterpriseID = configEID
			if err := persistEnterpriseIDState(configPath, configEID); err != nil {
				return "", fmt.Errorf("failed to persist enterprise ID state to %s: %w", configPath, err)
			}
			return configEID, nil
		}
		if enterpriseIDExistingCluster() {
			statePath, err := enterpriseIDStatePath(configPath)
			if err != nil {
				return "", err
			}
			return "", fmt.Errorf("enterprise ID is missing from %s and %s for an existing cluster; restore one of them to avoid changing cluster identity", configPath, statePath)
		}
	}

	if configEID != "" {
		cluster.ROI.EnterpriseID = configEID
		return configEID, nil
	}

	eid := strings.ReplaceAll(uuid.New().String(), "-", "")
	cluster.ROI.EnterpriseID = eid
	if configPath != "" {
		if err := persistEnterpriseID(configPath, eid); err != nil {
			return "", fmt.Errorf("failed to persist enterprise ID to %s: %w", configPath, err)
		}
		if err := persistEnterpriseIDState(configPath, eid); err != nil {
			return "", fmt.Errorf("failed to persist enterprise ID state to %s: %w", configPath, err)
		}
	}
	return eid, nil
}

func enterpriseIDStatePath(configPath string) (string, error) {
	configPath = strings.TrimSpace(configPath)
	if configPath == "" {
		return "", fmt.Errorf("config path is required to persist enterprise ID state")
	}
	return filepath.Join(filepath.Dir(configPath), ".roi-enterprise-id"), nil
}

func readEnterpriseIDState(configPath string) (string, error) {
	statePath, err := enterpriseIDStatePath(configPath)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(statePath)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("failed to read enterprise ID state from %s: %w", statePath, err)
	}
	return strings.TrimSpace(string(data)), nil
}

func persistEnterpriseIDState(configPath, eid string) error {
	statePath, err := enterpriseIDStatePath(configPath)
	if err != nil {
		return err
	}
	return os.WriteFile(statePath, []byte(strings.TrimSpace(eid)+"\n"), 0644)
}

func resolveRequestServerURL(cluster *v1alpha1.Cluster) string {
	if value := strings.TrimSpace(os.Getenv("ROI_REQUEST_SERVER_URL")); value != "" {
		return value
	}
	if cluster == nil {
		return ""
	}
	return strings.TrimSpace(cluster.ROI.RequestServerURL)
}

func newInstallTelemetry(cluster *v1alpha1.Cluster, mode install.InstallMode, packageMode install.PackageMode, bootstrapNode *v1alpha1.HostConfig) *telemetry.Session {
	opts := telemetry.Options{
		EID:             strings.TrimSpace(cluster.ROI.EnterpriseID),
		ROIVersion:      strings.TrimSpace(version.GetShortVersion()),
		RainbondVersion: strings.TrimSpace(cluster.Rainbond.Version),
		InstallMode:     string(mode),
		PackageMode:     string(packageMode),
		NodeCount:       len(cluster.Hosts),
		MasterCount:     len(cluster.RoleGroups.Master),
		WorkerCount:     len(cluster.RoleGroups.Worker),
	}
	if bootstrapNode != nil {
		opts.BootstrapHost = bootstrapNode.Name
		opts.BootstrapIP = bootstrapNode.Address
	}

	return telemetry.NewSession(telemetry.NewRequestServerSender(resolveRequestServerURL(cluster)), opts)
}

func persistEnterpriseID(configPath, eid string) error {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}

	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return err
	}
	if len(root.Content) == 0 {
		return fmt.Errorf("empty yaml document")
	}

	mapping := root.Content[0]
	if mapping.Kind != yaml.MappingNode {
		return fmt.Errorf("expected top-level mapping in %s", configPath)
	}

	roiNode := findMappingValue(mapping, "roi")
	if roiNode == nil {
		roiNode = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "roi"}, roiNode)
	}

	setMappingValue(roiNode, "enterpriseID", eid)

	updated, err := yaml.Marshal(&root)
	if err != nil {
		return err
	}
	return os.WriteFile(configPath, updated, 0644)
}

func findMappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func setMappingValue(node *yaml.Node, key, value string) {
	if node == nil {
		return
	}
	if node.Kind != yaml.MappingNode {
		node.Kind = yaml.MappingNode
		node.Tag = "!!map"
		node.Content = nil
	}

	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			node.Content[i+1].Kind = yaml.ScalarNode
			node.Content[i+1].Tag = "!!str"
			node.Content[i+1].Value = value
			return
		}
	}

	node.Content = append(node.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value},
	)
}

func flushTelemetry(reporter *telemetry.Session) {
	if reporter == nil {
		return
	}
	if reporter.Flush(2 * time.Second) {
		return
	}
	logger.Log.Warn("message: [telemetry] pending ROI telemetry did not flush before exit")
}

// generateAndSaveConfig generates a single-node configuration and saves it to file
func generateAndSaveConfig(configPath string) (*v1alpha1.Cluster, error) {
	// Get hostname
	hostname, err := os.Hostname()
	if err != nil {
		hostname = "node1"
	}

	// Detect primary IP address
	hostIP := detectPrimaryIP()
	if hostIP == "" {
		// Fallback to hostname if IP detection fails
		hostIP = hostname
	}

	fmt.Printf("Host Information:\n")
	fmt.Printf("  - Name: %s\n", hostname)
	fmt.Printf("  - IP Address: %s\n", hostIP)
	fmt.Printf("  - Installation: Local (no SSH required)\n")
	fmt.Println()

	// Generate single-node configuration
	cluster := v1alpha1.GenerateSingleNodeConfig(hostIP, "root", hostname)

	// Apply defaults
	cluster.ApplyDefaults()
	cluster.AutoInfer()

	// Save configuration to file (need to clear kubernetes field for YAML output)
	// Create a copy for saving
	clusterForSave := *cluster
	clusterForSave.Kubernetes = v1alpha1.KubernetesConfig{} // Clear kubernetes field to avoid writing defaults

	data, err := v1alpha1.MarshalYAML(&clusterForSave)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal configuration: %w", err)
	}

	if err := os.WriteFile(configPath, data, 0644); err != nil {
		return nil, fmt.Errorf("failed to write configuration file: %w", err)
	}

	// Return the cluster with full defaults applied (not the saved version)
	return cluster, nil
}

func loadClusterConfigFrom(configFile string) (*v1alpha1.Cluster, install.InstallMode, error) {
	original := upConfig
	upConfig = configFile
	defer func() {
		upConfig = original
	}()
	return loadClusterConfig()
}

// loadClusterConfig loads cluster configuration from file
func loadClusterConfig() (*v1alpha1.Cluster, install.InstallMode, error) {
	// Determine config file path
	configFile := upConfig
	if configFile == "" {
		// Try default config files
		if _, err := os.Stat("cluster.yaml"); err == nil {
			configFile = "cluster.yaml"
		} else if _, err := os.Stat("config.yaml"); err == nil {
			configFile = "config.yaml"
		} else {
			return nil, "", fmt.Errorf("no configuration file found (tried: cluster.yaml, config.yaml)\nPlease specify with -f flag or create cluster.yaml")
		}
	}

	fmt.Printf("📝 Loading configuration from %s...\n", configFile)
	upConfig = configFile

	cluster, err := v1alpha1.LoadConfig(configFile)
	if err != nil {
		return nil, "", fmt.Errorf("failed to load configuration: %w", err)
	}

	fmt.Printf("✓ Configuration loaded\n")

	// Validate configuration
	fmt.Print("🔍 Validating configuration... ")
	if err := cluster.Validate(); err != nil {
		fmt.Println("✗ FAILED")
		return nil, "", fmt.Errorf("configuration validation failed: %w", err)
	}
	fmt.Println("✓")

	fmt.Printf("  Hosts: %d\n\n", len(cluster.Hosts))

	// Determine mode
	mode := install.DetermineMode(cluster)

	// Validate mode compatibility
	if err := install.ValidateMode(mode, cluster); err != nil {
		return nil, "", fmt.Errorf("mode validation failed: %w", err)
	}

	return cluster, mode, nil
}

// determinePhases determines which phases to execute based on flags
func determinePhases(mode install.InstallMode, cluster *v1alpha1.Cluster) ([]string, error) {
	stageValue := strings.TrimSpace(upStages)

	if upPhasePrepare && stageValue != "" {
		return nil, fmt.Errorf("--prepare cannot be combined with --stage")
	}

	if upPhasePrepare {
		return []string{"prepare"}, nil
	}

	if stageValue == "" {
		return install.GetRequiredPhases(mode, cluster), nil
	}

	selectedStages, err := parseStages(stageValue)
	if err != nil {
		return nil, err
	}

	phases := []string{"prepare"}
	for _, stage := range upStageOrder {
		if !selectedStages[stage] {
			continue
		}

		switch stage {
		case "nfs":
			if cluster.Storage.NFS.Enabled {
				phases = append(phases, stage)
			} else {
				fmt.Println("⚠️  Warning: --stage includes nfs but NFS is not enabled in config")
			}
		case "mysql":
			if cluster.Database.MySQL.Enabled {
				phases = append(phases, stage)
			} else {
				fmt.Println("⚠️  Warning: --stage includes mysql but MySQL is not enabled in config")
			}
		default:
			phases = append(phases, stage)
		}
	}

	if len(phases) == 1 {
		return nil, fmt.Errorf("no enabled stages matched --stage %q", stageValue)
	}

	return phases, nil
}

func parseStages(raw string) (map[string]bool, error) {
	selected := make(map[string]bool)
	if strings.TrimSpace(raw) == "" {
		return selected, nil
	}

	allowed := make(map[string]bool, len(upStageOrder))
	for _, stage := range upStageOrder {
		allowed[stage] = true
	}

	for _, item := range strings.Split(raw, ",") {
		stage := strings.ToLower(strings.TrimSpace(item))
		if stage == "" {
			continue
		}
		if stage == "prepare" {
			return nil, fmt.Errorf("prepare is always managed automatically and cannot be used in --stage")
		}
		if !allowed[stage] {
			return nil, fmt.Errorf("invalid stage %q (allowed: %s)", stage, strings.Join(upStageOrder, ","))
		}
		selected[stage] = true
	}

	return selected, nil
}

// displayInstallationPlan shows what will be installed
func displayInstallationPlan(cluster *v1alpha1.Cluster, mode install.InstallMode, phases []string, bootstrapNode *v1alpha1.HostConfig) {
	fmt.Println("📋 Installation Plan:")
	fmt.Printf("  Mode: %s\n", mode)
	fmt.Printf("  %s\n", install.GetModeDescription(mode))
	if bootstrapNode != nil {
		fmt.Printf("  Bootstrap Node: %s", bootstrapNode.Name)
		if bootstrapNode.Address != "" {
			fmt.Printf(" (%s)", bootstrapNode.Address)
		}
		fmt.Println()
	}
	fmt.Println("\n  Phases to Execute:")
	for i, phase := range phases {
		fmt.Printf("    %d. %s\n", i+1, phase)
	}

	fmt.Println("\n  Components:")
	fmt.Printf("    - Kubernetes: %s (mirror: %s)\n", cluster.Kubernetes.Version, cluster.Kubernetes.Mirror)

	if cluster.Storage.NFS.Enabled {
		if cluster.IsSingleNodeMode() {
			fmt.Printf("    - Storage: NFS [default] (server: %s, path: %s)\n", cluster.GetNFSServerIP(), cluster.Storage.NFS.SharePath)
		} else {
			fmt.Printf("    - Storage: NFS (server: %s, path: %s)\n", cluster.GetNFSServerIP(), cluster.Storage.NFS.SharePath)
		}
	} else {
		fmt.Println("    - Storage: Local path provisioner")
	}

	if cluster.Database.MySQL.Enabled {
		fmt.Println("    - Database: External MySQL cluster")
	} else {
		fmt.Println("    - Database: Rainbond built-in")
	}

	if cluster.Registry.External.Enabled {
		fmt.Printf("    - Registry: External (%s/%s)\n", cluster.Registry.External.Domain, cluster.Registry.External.Namespace)
	} else {
		fmt.Println("    - Registry: Rainbond built-in")
	}

	fmt.Printf("    - Rainbond: %s\n", cluster.Rainbond.Version)
	fmt.Println()
}

func detectAffectedAppArmorHosts(cluster *v1alpha1.Cluster, sshManager scope.SSHManager) ([]string, []string) {
	if cluster == nil || sshManager == nil {
		return nil, nil
	}
	var affected []string
	var warnings []string
	for i := range cluster.Hosts {
		host := &cluster.Hosts[i]
		if !optimize.ShouldManageAppArmorForHost(cluster, host.Name) {
			continue
		}
		conn, err := sshManager.Connect(host)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("could not inspect %s before confirmation (%v); prepare will re-check", host.Name, err))
			continue
		}
		status, err := optimize.InspectAppArmorHost(conn)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("could not inspect %s before confirmation (%v); prepare will re-check", host.Name, err))
			continue
		}
		if !status.ApplicableForInitialCheck(cluster.Kubernetes.Version) {
			continue
		}
		if status.Knob == "1" {
			affected = append(affected, host.Name)
		}
	}
	return affected, warnings
}

func detectLocalAffectedAppArmorHosts(cluster *v1alpha1.Cluster) []string {
	if cluster == nil || len(cluster.Hosts) == 0 {
		return nil
	}
	if optimize.IsRKE2VersionKnownPatched(cluster.Kubernetes.Version) {
		return nil
	}
	data, err := os.ReadFile(optimize.AppArmorProcPath)
	if err != nil || strings.TrimSpace(string(data)) != "1" {
		return nil
	}
	if modData, err := os.ReadFile(optimize.AppArmorModuleEnabledPath); err == nil && strings.EqualFold(strings.TrimSpace(string(modData)), "N") {
		return nil
	}
	var affected []string
	for i := range cluster.Hosts {
		host := &cluster.Hosts[i]
		if optimize.ShouldManageAppArmorForHost(cluster, host.Name) {
			affected = append(affected, host.Name)
		}
	}
	return affected
}

func formatAppArmorPlanNotice(affectedHosts []string) string {
	return optimize.FormatAppArmorPlanNotice(affectedHosts)
}

func validateBootstrapExecution(cluster *v1alpha1.Cluster) (*v1alpha1.HostConfig, error) {
	if cluster == nil {
		return nil, fmt.Errorf("cluster configuration is nil")
	}

	firstServer := cluster.GetFirstServer()
	if firstServer == nil {
		return nil, fmt.Errorf("no bootstrap node found: cluster must define at least one server node")
	}

	if !cluster.IsFullServerNode(firstServer.Name) {
		return nil, fmt.Errorf("bootstrap node %s must be a full-role node in both roleGroups.etcd and roleGroups.master", firstServer.Name)
	}

	if !isBootstrapNodeLocal(firstServer) {
		return nil, fmt.Errorf("roi up must be executed on the bootstrap node %s", firstServer.Name)
	}

	return firstServer, nil
}

func isBootstrapNodeLocal(host *v1alpha1.HostConfig) bool {
	if host == nil {
		return false
	}

	for _, candidate := range []string{host.Name, host.Address, host.InternalAddress} {
		if isLocalAddress(candidate) {
			return true
		}
	}

	return false
}

func isLocalAddress(address string) bool {
	if address == "" {
		return false
	}
	if address == "127.0.0.1" || address == "localhost" || address == "::1" {
		return true
	}

	currentHostname, err := os.Hostname()
	if err == nil && address == currentHostname {
		return true
	}

	targetIP := net.ParseIP(address)
	if targetIP == nil {
		return false
	}

	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP == nil {
			continue
		}
		if ipNet.IP.Equal(targetIP) {
			return true
		}
	}

	return false
}

// executePhases executes the selected installation phases
func executePhases(executor *install.Executor, phases []string, reporter *telemetry.Session) error {
	for i, phase := range phases {
		fmt.Printf("\n[%d/%d] Executing phase: %s\n", i+1, len(phases), phase)
		fmt.Println("---")
		if reporter != nil {
			reporter.StartPhase(phase, i+1, len(phases))
		}

		phaseStart := time.Now()
		if err := executePhase(executor, phase); err != nil {
			if reporter != nil {
				reporter.FailPhase(phase, err)
			}
			return fmt.Errorf("phase %s failed: %w", phase, err)
		}
		if reporter != nil {
			reporter.CompletePhase(phase, time.Since(phaseStart))
		}

		fmt.Printf("✓ Phase %s completed\n", phase)
	}
	return nil
}

type telemetryLogHook struct {
	reporter *telemetry.Session
}

func newTelemetryLogHook(reporter *telemetry.Session) *telemetryLogHook {
	return &telemetryLogHook{reporter: reporter}
}

func (h *telemetryLogHook) Levels() []logrus.Level {
	return []logrus.Level{
		logrus.WarnLevel,
		logrus.ErrorLevel,
		logrus.FatalLevel,
		logrus.PanicLevel,
	}
}

func (h *telemetryLogHook) Fire(entry *logrus.Entry) error {
	if h == nil || h.reporter == nil || entry == nil {
		return nil
	}
	h.reporter.ReportLog(entry.Level.String(), entry.Message)
	return nil
}

// executePhase executes a single phase using reflection to call executor method
func executePhase(executor *install.Executor, phase string) error {
	// Map phase names to executor methods
	switch phase {
	case "prepare":
		return executor.ExecutePhase("prepare")
	case "rke2":
		return executor.ExecutePhase("rke2")
	case "nfs":
		return executor.ExecutePhase("nfs")
	case "mysql":
		return executor.ExecutePhase("mysql")
	case "rainbond":
		return executor.ExecutePhase("rainbond")
	// Storage-specific phases
	case "storage-nfs":
		return executor.ExecutePhase("storage-nfs")
	case "storage-nfs-provisioner":
		return executor.ExecutePhase("storage-nfs-provisioner")
	default:
		return fmt.Errorf("unknown phase: %s", phase)
	}
}

func shouldShowSuccessMessage(phases []string) bool {
	for _, phase := range phases {
		if phase == "rainbond" {
			return true
		}
	}
	return false
}

// showSuccessMessage displays post-installation information
func showSuccessMessage(cluster *v1alpha1.Cluster, mode install.InstallMode) {
	fmt.Println()
	fmt.Println("✅ Installation completed successfully!")
	fmt.Println()
	fmt.Println("📝 Next Steps:")

	// Get access IP (use gateway node IP)
	accessIP := "localhost"

	// Priority 1: Use configured Gateway nodes
	gatewayHosts := cluster.GetGatewayHosts()
	if len(gatewayHosts) > 0 {
		accessIP = gatewayHosts[0].Address
	} else {
		// Priority 2: Use first Master node as fallback
		masterHosts := cluster.GetMasterHosts()
		if len(masterHosts) > 0 {
			accessIP = masterHosts[0].Address
		}
	}

	if accessIP == "127.0.0.1" {
		accessIP = "localhost"
	}

	fmt.Println("  1. Access Rainbond console:")
	fmt.Printf("     http://%s:7070\n", accessIP)
	fmt.Println()
	fmt.Println("  2. Check cluster status:")
	fmt.Println("     kubectl get nodes")
	fmt.Println("     kubectl get pods -n rbd-system")
	fmt.Println()
}

// confirmInstallation prompts user to confirm installation
func confirmInstallation() bool {
	fmt.Print("Continue with installation? [y/N]: ")
	var response string
	fmt.Scanln(&response)

	return response == "y" || response == "Y" || response == "yes" || response == "Yes"
}

// printRainbondBanner prints the Rainbond ASCII art logo
func printRainbondBanner() {
	banner := `
 ██████╗  █████╗ ██╗███╗   ██╗██████╗  ██████╗ ███╗   ██╗██████╗
 ██╔══██╗██╔══██╗██║████╗  ██║██╔══██╗██╔═══██╗████╗  ██║██╔══██╗
 ██████╔╝███████║██║██╔██╗ ██║██████╔╝██║   ██║██╔██╗ ██║██║  ██║
 ██╔══██╗██╔══██║██║██║╚██╗██║██╔══██╗██║   ██║██║╚██╗██║██║  ██║
 ██║  ██║██║  ██║██║██║ ╚████║██████╔╝╚██████╔╝██║ ╚████║██████╔╝
 ╚═╝  ╚═╝╚═╝  ╚═╝╚═╝╚═╝  ╚═══╝╚═════╝  ╚═════╝ ╚═╝  ╚═══╝╚═════╝

             Rainbond Offline Installer (ROI)
           ========================================
`
	fmt.Println(banner)
}

// detectPrimaryIP detects the primary non-loopback IP address of the host
func detectPrimaryIP() string {
	// Get all network interfaces
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}

	// Iterate through addresses to find a valid non-loopback IP
	for _, addr := range addrs {
		// Check if it's an IP address (not a network address)
		if ipNet, ok := addr.(*net.IPNet); ok && !ipNet.IP.IsLoopback() {
			// Prefer IPv4 addresses
			if ipNet.IP.To4() != nil {
				return ipNet.IP.String()
			}
		}
	}

	return ""
}

// ensureOfflinePackages checks and downloads offline packages if needed
func ensureOfflinePackages(cluster *v1alpha1.Cluster) error {
	outputDir := cluster.InstallMode.OfflinePkgDir
	if outputDir == "" {
		outputDir = "./offline-packages"
	}
	// excludeSourceBuild=true: roi up 不下载源码构建包，需要单独使用 roi addon sourcebuild
	return runDownload(outputDir, nil, false, true, cluster.Kubernetes.Version, cluster.Rainbond.Version, "", false, true, false)
}
