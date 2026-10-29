package roi

import (
	"bytes"
	"errors"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/cluster/addnode"
	clusterstatus "github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/install"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

func TestDeterminePhasesPrependsPrepareForStageSelections(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upStages = "rainbond,rke2,nfs"

	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()
	cluster.Storage.NFS.Enabled = true

	got, err := determinePhases(install.ModeSingleNode, cluster)
	if err != nil {
		t.Fatalf("determinePhases() error = %v, want nil", err)
	}
	want := []string{"prepare", "rke2", "nfs", "rainbond"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("determinePhases() = %v, want %v", got, want)
	}
}

func TestDeterminePhasesSupportsPrepareOnlyFlag(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upPhasePrepare = true

	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()

	got, err := determinePhases(install.ModeSingleNode, cluster)
	if err != nil {
		t.Fatalf("determinePhases() error = %v, want nil", err)
	}
	want := []string{"prepare"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("determinePhases() = %v, want %v", got, want)
	}
}

func TestDeterminePhasesSkipsUnselectedStages(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upStages = "nfs,rke2"

	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()
	cluster.Storage.NFS.Enabled = true
	cluster.Database.MySQL.Enabled = true

	got, err := determinePhases(install.ModeProduction, cluster)
	if err != nil {
		t.Fatalf("determinePhases() error = %v, want nil", err)
	}
	want := []string{"prepare", "rke2", "nfs"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("determinePhases() = %v, want %v", got, want)
	}
}

func TestParseStagesRejectsPrepare(t *testing.T) {
	if _, err := parseStages("prepare,rke2"); err == nil {
		t.Fatal("parseStages() = nil, want error when prepare is included")
	}
}

func TestParseStagesRejectsUnknownStage(t *testing.T) {
	if _, err := parseStages("rke2,unknown"); err == nil {
		t.Fatal("parseStages() = nil, want error for unknown stage")
	}
}

func TestNewUpCommandHidesPrepareFlag(t *testing.T) {
	cmd := NewUpCommand()

	flag := cmd.Flags().Lookup("prepare")
	if flag == nil {
		t.Fatal("prepare flag not registered")
	}
	if !flag.Hidden {
		t.Fatal("prepare flag should be hidden")
	}
}

func TestNewUpCommandDoesNotRegisterStorageLVMFlag(t *testing.T) {
	cmd := NewUpCommand()

	if flag := cmd.Flags().Lookup("storage-lvm"); flag != nil {
		t.Fatalf("storage-lvm flag should be removed, got %#v", flag)
	}
}

func TestNewUpCommandRegistersStageFlag(t *testing.T) {
	cmd := NewUpCommand()

	flag := cmd.Flags().Lookup("stage")
	if flag == nil {
		t.Fatal("stage flag not registered")
	}
	if got := flag.DefValue; got != "" {
		t.Fatalf("stage flag default = %q, want empty string", got)
	}
}

func TestNewUpCommandDoesNotRegisterLegacyPhaseFlags(t *testing.T) {
	cmd := NewUpCommand()

	for _, name := range []string{"rke2", "mysql", "rainbond", "storage-nfs", "storage-nfs-provisioner"} {
		if flag := cmd.Flags().Lookup(name); flag != nil {
			t.Fatalf("%s flag should be removed, got %#v", name, flag)
		}
	}
}

func TestNewUpCommandRegistersModeFlagWithOnlineDefault(t *testing.T) {
	cmd := NewUpCommand()

	flag := cmd.Flags().Lookup("mode")
	if flag == nil {
		t.Fatal("mode flag not registered")
	}
	if got := flag.DefValue; got != "online" {
		t.Fatalf("mode flag default = %q, want %q", got, "online")
	}
}

func TestNewUpCommandRegistersMultiArchFlag(t *testing.T) {
	cmd := NewUpCommand()

	flag := cmd.Flags().Lookup("multiarch")
	if flag == nil {
		t.Fatal("multiarch flag not registered")
	}
	if got := flag.DefValue; got != "false" {
		t.Fatalf("multiarch flag default = %q, want false", got)
	}
}

func TestValidateLifecycleFlagsRejectsMultiArchWithSingleMode(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upMultiArch = true
	upSingleMode = true

	err := validateLifecycleFlags()
	if err == nil {
		t.Fatal("validateLifecycleFlags() = nil, want conflict error")
	}
	if !strings.Contains(err.Error(), "--multiarch") || !strings.Contains(err.Error(), "--single") {
		t.Fatalf("validateLifecycleFlags() error = %q, want both conflicting flags", err)
	}
}

func TestBuildUpInstallOptionsPropagatesMultiArch(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upMultiArch = true
	opts := buildUpInstallOptions(install.ModeProduction, install.PackageModeOffline)

	if !opts.MultiArch {
		t.Fatal("buildUpInstallOptions() MultiArch = false, want true")
	}
	if opts.Mode != install.ModeProduction {
		t.Fatalf("buildUpInstallOptions() Mode = %q, want %q", opts.Mode, install.ModeProduction)
	}
	if opts.PackageMode != string(install.PackageModeOffline) {
		t.Fatalf("buildUpInstallOptions() PackageMode = %q, want offline", opts.PackageMode)
	}
}

func TestNewUpCommandRegistersPruneNodesFlag(t *testing.T) {
	cmd := NewUpCommand()

	flag := cmd.Flags().Lookup("prune-nodes")
	if flag == nil {
		t.Fatal("prune-nodes flag not registered")
	}
	if got := flag.DefValue; got != "" {
		t.Fatalf("prune-nodes flag default = %q, want empty string", got)
	}
}

func TestNewUpCommandRegistersAddNodesFlag(t *testing.T) {
	cmd := NewUpCommand()

	flag := cmd.Flags().Lookup("add-nodes")
	if flag == nil {
		t.Fatal("add-nodes flag not registered")
	}
	if got := flag.DefValue; got != "" {
		t.Fatalf("add-nodes flag default = %q, want empty string", got)
	}
}

func TestNewUpCommandKeepsFlagRegistrationOrder(t *testing.T) {
	cmd := NewUpCommand()

	if cmd.Flags().SortFlags {
		t.Fatal("roi up flags should keep registration order")
	}
}

func TestNewUpCommandDoesNotPrintUsageForRuntimeErrors(t *testing.T) {
	cmd := NewUpCommand()

	if !cmd.SilenceUsage {
		t.Fatal("roi up should not print command usage when installation returns a runtime error")
	}
}

func TestParsePruneNodesFlag(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{
			name: "empty value returns no nodes",
			raw:  "",
			want: nil,
		},
		{
			name: "comma separated values are preserved in order",
			raw:  "worker-2,worker-3",
			want: []string{"worker-2", "worker-3"},
		},
		{
			name: "spaces and empty items are ignored",
			raw:  " worker-2, , worker-3 ,,worker-4 ",
			want: []string{"worker-2", "worker-3", "worker-4"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parsePruneNodes(tt.raw)
			if len(got) != len(tt.want) {
				t.Fatalf("parsePruneNodes() length = %d, want %d (%v)", len(got), len(tt.want), got)
			}
			for i := range tt.want {
				if got[i] != tt.want[i] {
					t.Fatalf("parsePruneNodes()[%d] = %q, want %q (full=%v)", i, got[i], tt.want[i], got)
				}
			}
		})
	}
}

func TestExplainPruneConfigLoadErrorKeepsOriginalErrorAndRecoverySteps(t *testing.T) {
	err := explainPruneConfigLoadError(errors.New("node 'worker-2' not found in hosts"), []string{"worker-2"})
	if err == nil {
		t.Fatal("explainPruneConfigLoadError() = nil, want error")
	}
	for _, want := range []string{
		"node 'worker-2' not found in hosts",
		"keep worker-2 in both hosts and roleGroups",
		"automatically removes successfully pruned nodes",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("explainPruneConfigLoadError() = %q, want %q", err, want)
		}
	}
}

func TestExplainPruneConfigLoadErrorWithoutTargetsReturnsOriginal(t *testing.T) {
	original := errors.New("load failed")
	if got := explainPruneConfigLoadError(original, nil); got != original {
		t.Fatalf("explainPruneConfigLoadError() = %v, want original error", got)
	}
}

func TestParseAddNodesFlag(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{
			name: "empty value returns no nodes",
			raw:  "",
			want: nil,
		},
		{
			name: "comma separated values are preserved in order",
			raw:  "worker-2,worker-3",
			want: []string{"worker-2", "worker-3"},
		},
		{
			name: "spaces and empty items are ignored",
			raw:  " worker-2, , worker-3 ,,worker-4 ",
			want: []string{"worker-2", "worker-3", "worker-4"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseNodeList(tt.raw)
			if len(got) != len(tt.want) {
				t.Fatalf("parseNodeList() length = %d, want %d (%v)", len(got), len(tt.want), got)
			}
			for i := range tt.want {
				if got[i] != tt.want[i] {
					t.Fatalf("parseNodeList()[%d] = %q, want %q (full=%v)", i, got[i], tt.want[i], got)
				}
			}
		})
	}
}

func TestValidateLifecycleFlagsAllowsAddAndPruneTogether(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upAddNodes = "worker-2"
	upPruneNodes = "worker-3"

	if err := validateLifecycleFlags(); err != nil {
		t.Fatalf("validateLifecycleFlags() error = %v, want nil for mixed lifecycle run", err)
	}
}

func TestValidateLifecycleFlagsRejectsAddNodesWithStage(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upAddNodes = "worker-2"
	upStages = "rke2"

	if err := validateLifecycleFlags(); err == nil {
		t.Fatal("validateLifecycleFlags() = nil, want error when add-nodes is combined with stage")
	}
}

func TestValidateLifecycleFlagsRejectsLifecycleFlagsWithSingleMode(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upPruneNodes = "worker-2"
	upSingleMode = true

	if err := validateLifecycleFlags(); err == nil {
		t.Fatal("validateLifecycleFlags() = nil, want error when lifecycle flags are combined with single mode")
	}
}

func TestResolveUpPackageModeDefaultsToOnline(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upPackageMode = ""

	got, err := resolveUpPackageMode()
	if err != nil {
		t.Fatalf("resolveUpPackageMode() error = %v, want nil", err)
	}
	if got != install.PackageModeOnline {
		t.Fatalf("resolveUpPackageMode() = %s, want %s", got, install.PackageModeOnline)
	}
}

func TestResolveUpPackageModeSupportsOffline(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upPackageMode = "offline"

	got, err := resolveUpPackageMode()
	if err != nil {
		t.Fatalf("resolveUpPackageMode() error = %v, want nil", err)
	}
	if got != install.PackageModeOffline {
		t.Fatalf("resolveUpPackageMode() = %s, want %s", got, install.PackageModeOffline)
	}
}

func TestResolveUpPackageModeRejectsInvalidValue(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upPackageMode = "invalid"

	if _, err := resolveUpPackageMode(); err == nil {
		t.Fatal("resolveUpPackageMode() = nil, want error for invalid mode")
	}
}

func TestDisplayInstallationPlanShowsExternalRegistryWhenConfigured(t *testing.T) {
	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.Registry.External = v1alpha1.ExternalRegistryConfig{
		Enabled:   true,
		Domain:    "registry.example.com",
		Namespace: "rainbond",
		Username:  "admin",
		Password:  "secret",
	}
	cluster.ApplyDefaults()

	output := captureStdout(t, func() {
		displayInstallationPlan(cluster, install.ModeSingleNode, []string{"prepare", "rke2", "rainbond"}, cluster.GetFirstServer())
	})

	if !strings.Contains(output, "Registry: External (registry.example.com/rainbond)") {
		t.Fatalf("expected external registry plan output, got:\n%s", output)
	}
}

func TestValidateBootstrapExecutionRejectsNonFullRoleFirstServer(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "node-180", Address: "10.0.0.180", InternalAddress: "10.0.0.180"},
			{Name: "node-181", Address: "10.0.0.181", InternalAddress: "10.0.0.181"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Master: []string{"node-180"},
			Etcd:   []string{"node-181"},
		},
	}

	if _, err := validateBootstrapExecution(cluster); err == nil {
		t.Fatal("validateBootstrapExecution() = nil, want error when first server is not full-role")
	}
}

func TestValidateBootstrapExecutionRejectsWhenNotRunningOnBootstrapNode(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "node-180", Address: "10.0.0.180", InternalAddress: "10.0.0.180"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Master: []string{"node-180"},
			Etcd:   []string{"node-180"},
		},
	}

	if _, err := validateBootstrapExecution(cluster); err == nil {
		t.Fatal("validateBootstrapExecution() = nil, want error when roi is not running on bootstrap node")
	}
}

func TestDisplayInstallationPlanShowsBootstrapNode(t *testing.T) {
	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()

	output := captureStdout(t, func() {
		displayInstallationPlan(cluster, install.ModeSingleNode, []string{"prepare", "rke2"}, cluster.GetFirstServer())
	})

	if !strings.Contains(output, "Bootstrap Node:") {
		t.Fatalf("expected bootstrap node in plan output, got:\n%s", output)
	}
}

func TestShouldShowSuccessMessageOnlyForRainbondPhase(t *testing.T) {
	tests := []struct {
		name   string
		phases []string
		want   bool
	}{
		{
			name:   "rke2 stage only",
			phases: []string{"prepare", "rke2"},
			want:   false,
		},
		{
			name:   "full install",
			phases: []string{"prepare", "rke2", "rainbond"},
			want:   true,
		},
		{
			name:   "rainbond stage selection",
			phases: []string{"prepare", "rainbond"},
			want:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldShowSuccessMessage(tt.phases); got != tt.want {
				t.Fatalf("shouldShowSuccessMessage(%v) = %v, want %v", tt.phases, got, tt.want)
			}
		})
	}
}

func TestEnsureEnterpriseIDPersistsGeneratedValue(t *testing.T) {
	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()

	configPath := filepath.Join(t.TempDir(), "cluster.yaml")
	if err := cluster.SaveToFile(configPath); err != nil {
		t.Fatalf("SaveToFile() error = %v", err)
	}

	eid, err := ensureEnterpriseID(cluster, configPath)
	if err != nil {
		t.Fatalf("ensureEnterpriseID() error = %v", err)
	}
	if eid == "" {
		t.Fatal("ensureEnterpriseID() returned empty EID")
	}
	if len(eid) != 32 {
		t.Fatalf("ensureEnterpriseID() length = %d, want 32 (%q)", len(eid), eid)
	}
	if cluster.ROI.EnterpriseID != eid {
		t.Fatalf("cluster ROI enterprise ID = %q, want %q", cluster.ROI.EnterpriseID, eid)
	}

	reloaded, err := v1alpha1.LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if reloaded.ROI.EnterpriseID != eid {
		t.Fatalf("reloaded ROI enterprise ID = %q, want %q", reloaded.ROI.EnterpriseID, eid)
	}

	stateData, err := os.ReadFile(testEnterpriseIDStatePath(configPath))
	if err != nil {
		t.Fatalf("ReadFile(state) error = %v", err)
	}
	if got := strings.TrimSpace(string(stateData)); got != eid {
		t.Fatalf("state file enterprise ID = %q, want %q", got, eid)
	}
}

func TestEnsureEnterpriseIDReusesExistingValue(t *testing.T) {
	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()
	cluster.ROI.EnterpriseID = "1234567890abcdef1234567890abcdef"

	configPath := filepath.Join(t.TempDir(), "cluster.yaml")
	if err := cluster.SaveToFile(configPath); err != nil {
		t.Fatalf("SaveToFile() error = %v", err)
	}

	eid, err := ensureEnterpriseID(cluster, configPath)
	if err != nil {
		t.Fatalf("ensureEnterpriseID() error = %v", err)
	}
	if eid != "1234567890abcdef1234567890abcdef" {
		t.Fatalf("ensureEnterpriseID() = %q, want existing EID", eid)
	}

	reloaded, err := v1alpha1.LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if reloaded.ROI.EnterpriseID != eid {
		t.Fatalf("reloaded ROI enterprise ID = %q, want %q", reloaded.ROI.EnterpriseID, eid)
	}

	stateData, err := os.ReadFile(testEnterpriseIDStatePath(configPath))
	if err != nil {
		t.Fatalf("ReadFile(state) error = %v", err)
	}
	if got := strings.TrimSpace(string(stateData)); got != eid {
		t.Fatalf("state file enterprise ID = %q, want %q", got, eid)
	}
}

func TestEnsureEnterpriseIDRestoresFromStateFile(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "cluster.yaml")
	raw := `
hosts:
  - name: node1
    address: 172.16.0.169
    user: root
    password: secret
roleGroups:
  etcd: [node1]
  master: [node1]
rainbond:
  version: ` + version.RainbondVersion + `
`
	if err := os.WriteFile(configPath, []byte(strings.TrimSpace(raw)+"\n"), 0644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	want := "abcdefabcdefabcdefabcdefabcdefab"
	if err := os.WriteFile(testEnterpriseIDStatePath(configPath), []byte(want+"\n"), 0644); err != nil {
		t.Fatalf("WriteFile(state) error = %v", err)
	}

	cluster, _, err := loadClusterConfigFrom(configPath)
	if err != nil {
		t.Fatalf("loadClusterConfigFrom() error = %v", err)
	}

	got, err := ensureEnterpriseID(cluster, configPath)
	if err != nil {
		t.Fatalf("ensureEnterpriseID() error = %v", err)
	}
	if got != want {
		t.Fatalf("ensureEnterpriseID() = %q, want %q", got, want)
	}

	reloaded, err := v1alpha1.LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if reloaded.ROI.EnterpriseID != want {
		t.Fatalf("reloaded ROI enterprise ID = %q, want %q", reloaded.ROI.EnterpriseID, want)
	}
}

func TestEnsureEnterpriseIDPrefersStateFileOverConfig(t *testing.T) {
	cluster := v1alpha1.GenerateSingleNodeConfig("172.16.0.169", "root", "node1")
	cluster.ApplyDefaults()
	cluster.ROI.EnterpriseID = "1234567890abcdef1234567890abcdef"

	configPath := filepath.Join(t.TempDir(), "cluster.yaml")
	if err := cluster.SaveToFile(configPath); err != nil {
		t.Fatalf("SaveToFile() error = %v", err)
	}

	want := "fedcbafedcbafedcbafedcbafedcbafe"
	if err := os.WriteFile(testEnterpriseIDStatePath(configPath), []byte(want+"\n"), 0644); err != nil {
		t.Fatalf("WriteFile(state) error = %v", err)
	}

	got, err := ensureEnterpriseID(cluster, configPath)
	if err != nil {
		t.Fatalf("ensureEnterpriseID() error = %v", err)
	}
	if got != want {
		t.Fatalf("ensureEnterpriseID() = %q, want %q", got, want)
	}

	reloaded, err := v1alpha1.LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if reloaded.ROI.EnterpriseID != want {
		t.Fatalf("reloaded ROI enterprise ID = %q, want %q", reloaded.ROI.EnterpriseID, want)
	}
}

func TestEnsureEnterpriseIDRejectsMissingStateForExistingCluster(t *testing.T) {
	reset := snapshotEnterpriseIDCheck()
	defer reset()

	enterpriseIDExistingCluster = func() bool {
		return true
	}

	configPath := filepath.Join(t.TempDir(), "cluster.yaml")
	raw := `
hosts:
  - name: node1
    address: 172.16.0.169
    user: root
    password: secret
roleGroups:
  etcd: [node1]
  master: [node1]
rainbond:
  version: ` + version.RainbondVersion + `
`
	if err := os.WriteFile(configPath, []byte(strings.TrimSpace(raw)+"\n"), 0644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	cluster, _, err := loadClusterConfigFrom(configPath)
	if err != nil {
		t.Fatalf("loadClusterConfigFrom() error = %v", err)
	}

	if _, err := ensureEnterpriseID(cluster, configPath); err == nil {
		t.Fatal("ensureEnterpriseID() error = nil, want existing cluster guardrail")
	}
}

func TestEnsureEnterpriseIDDoesNotWriteDefaultKubernetesFields(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "cluster.yaml")
	raw := `
hosts:
  - name: node1
    address: 172.16.0.169
    user: root
    password: secret
roleGroups:
  etcd: [node1]
  master: [node1]
rainbond:
  version: ` + version.RainbondVersion + `
`
	if err := os.WriteFile(configPath, []byte(strings.TrimSpace(raw)+"\n"), 0644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	cluster, _, err := loadClusterConfigFrom(configPath)
	if err != nil {
		t.Fatalf("loadClusterConfigFrom() error = %v", err)
	}

	eid, err := ensureEnterpriseID(cluster, configPath)
	if err != nil {
		t.Fatalf("ensureEnterpriseID() error = %v", err)
	}
	if eid == "" {
		t.Fatal("ensureEnterpriseID() returned empty EID")
	}

	updated, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}

	content := string(updated)
	if !strings.Contains(content, "roi:") || !strings.Contains(content, "enterpriseID:") {
		t.Fatalf("expected roi.enterpriseID to be written, got:\n%s", content)
	}
	if strings.Contains(content, "kubernetes:") {
		t.Fatalf("expected kubernetes defaults to remain absent, got:\n%s", content)
	}
	if strings.Contains(content, "v1.30.4+rke2r1") {
		t.Fatalf("expected default kubernetes version to remain absent, got:\n%s", content)
	}
}

func TestEnsureEnterpriseIDPreservesExistingFilePermissions(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "cluster.yaml")
	raw := `
hosts:
  - name: node1
    address: 172.16.0.169
    user: root
    password: secret
roleGroups:
  etcd: [node1]
  master: [node1]
rainbond:
  version: ` + version.RainbondVersion + `
`
	if err := os.WriteFile(configPath, []byte(strings.TrimSpace(raw)+"\n"), 0600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	cluster, _, err := loadClusterConfigFrom(configPath)
	if err != nil {
		t.Fatalf("loadClusterConfigFrom() error = %v", err)
	}

	if _, err := ensureEnterpriseID(cluster, configPath); err != nil {
		t.Fatalf("ensureEnterpriseID() error = %v", err)
	}

	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Fatalf("config mode = %#o, want %#o", got, 0600)
	}
}

func TestExecuteNodeLifecyclePlanRoutesAddTargets(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upAddNodes = "worker2"

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "worker2", Address: "10.0.0.12", InternalAddress: "10.0.0.12", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Worker: []string{"worker2"},
		},
	}
	clusterScope := &scope.ClusterScope{Cluster: cluster}
	clusterState := &clusterstatus.ClusterStatus{
		Exists: true,
		Nodes:  map[string]*clusterstatus.NodeInfo{},
	}
	diff := &addnode.NodeDiff{
		NewNodes: []*v1alpha1.HostConfig{&cluster.Hosts[0]},
	}
	plan := &install.ExecutionPlan{
		Mode: install.PlanExpand,
	}

	originalAdd := executeAddNodeTargets
	originalPrune := executePruneNodeTargets
	defer func() {
		executeAddNodeTargets = originalAdd
		executePruneNodeTargets = originalPrune
	}()

	addCalled := false
	executeAddNodeTargets = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *clusterstatus.ClusterStatus, packageMode install.PackageMode) error {
		addCalled = true
		if len(nodes) != 1 || nodes[0].Name != "worker2" {
			t.Fatalf("nodes = %#v, want worker2", nodes)
		}
		return nil
	}
	executePruneNodeTargets = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
		t.Fatal("prune path should not be called for expand plan")
		return nil
	}

	if err := executeNodeLifecyclePlan(clusterScope, plan, clusterState, diff, install.PackageModeOffline, ""); err != nil {
		t.Fatalf("executeNodeLifecyclePlan() error = %v", err)
	}
	if !addCalled {
		t.Fatal("executeAddNodeTargets was not called")
	}
}

func TestExecuteNodeLifecyclePlanRoutesPruneTargets(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upPruneNodes = "worker2"

	configPath := writePruneExecutionConfig(t)
	cluster, err := v1alpha1.LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	clusterScope := &scope.ClusterScope{Cluster: cluster}
	clusterState := &clusterstatus.ClusterStatus{
		Exists: true,
		Nodes: map[string]*clusterstatus.NodeInfo{
			"worker2": {Name: "worker2", InternalIP: "10.0.0.12", RKE2Role: "agent"},
		},
	}
	plan := &install.ExecutionPlan{
		Mode: install.PlanPrune,
	}

	originalAdd := executeAddNodeTargets
	originalPrune := executePruneNodeTargets
	defer func() {
		executeAddNodeTargets = originalAdd
		executePruneNodeTargets = originalPrune
	}()

	pruneCalled := false
	executeAddNodeTargets = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *clusterstatus.ClusterStatus, packageMode install.PackageMode) error {
		t.Fatal("add path should not be called for prune plan")
		return nil
	}
	executePruneNodeTargets = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
		pruneCalled = true
		if len(nodes) != 1 || nodes[0].Name != "worker2" {
			t.Fatalf("nodes = %#v, want worker2", nodes)
		}
		return nil
	}

	if err := executeNodeLifecyclePlan(clusterScope, plan, clusterState, &addnode.NodeDiff{}, install.PackageModeOffline, configPath); err != nil {
		t.Fatalf("executeNodeLifecyclePlan() error = %v", err)
	}
	if !pruneCalled {
		t.Fatal("executePruneNodeTargets was not called")
	}
}

func TestExecuteNodeLifecyclePlanDeduplicatesAddTargetsFromPlan(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upAddNodes = "worker2,worker2"

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "worker2", Address: "10.0.0.12", InternalAddress: "10.0.0.12", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Worker: []string{"worker2"},
		},
	}
	clusterScope := &scope.ClusterScope{Cluster: cluster}
	clusterState := &clusterstatus.ClusterStatus{
		Exists: true,
		Nodes:  map[string]*clusterstatus.NodeInfo{},
	}
	diff := &addnode.NodeDiff{
		NewNodes: []*v1alpha1.HostConfig{&cluster.Hosts[0]},
	}
	plan := &install.ExecutionPlan{
		Mode: install.PlanExpand,
		Items: []install.PlanItem{
			{Action: "expand", Nodes: []string{"worker2"}},
		},
	}

	originalAdd := executeAddNodeTargets
	defer func() {
		executeAddNodeTargets = originalAdd
	}()

	executeAddNodeTargets = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig, clusterStatus *clusterstatus.ClusterStatus, packageMode install.PackageMode) error {
		if len(nodes) != 1 || nodes[0].Name != "worker2" {
			t.Fatalf("nodes = %#v, want a single worker2 target", nodes)
		}
		return nil
	}

	if err := executeNodeLifecyclePlan(clusterScope, plan, clusterState, diff, install.PackageModeOffline, ""); err != nil {
		t.Fatalf("executeNodeLifecyclePlan() error = %v", err)
	}
}

func TestExecuteNodeLifecyclePlanDeduplicatesPruneTargetsFromPlan(t *testing.T) {
	reset := snapshotUpFlags()
	defer reset()

	upPruneNodes = "worker2,worker2"

	configPath := writePruneExecutionConfig(t)
	cluster, err := v1alpha1.LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	clusterScope := &scope.ClusterScope{Cluster: cluster}
	clusterState := &clusterstatus.ClusterStatus{
		Exists: true,
		Nodes: map[string]*clusterstatus.NodeInfo{
			"worker2": {Name: "worker2", InternalIP: "10.0.0.12", RKE2Role: "agent"},
		},
	}
	plan := &install.ExecutionPlan{
		Mode: install.PlanPrune,
		Items: []install.PlanItem{
			{Action: "prune", Nodes: []string{"worker2"}},
		},
	}

	originalPrune := executePruneNodeTargets
	defer func() {
		executePruneNodeTargets = originalPrune
	}()

	executePruneNodeTargets = func(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
		if len(nodes) != 1 || nodes[0].Name != "worker2" {
			t.Fatalf("nodes = %#v, want a single worker2 target", nodes)
		}
		return nil
	}

	if err := executeNodeLifecyclePlan(clusterScope, plan, clusterState, &addnode.NodeDiff{}, install.PackageModeOffline, configPath); err != nil {
		t.Fatalf("executeNodeLifecyclePlan() error = %v", err)
	}
}

func snapshotUpFlags() func() {
	phasePrepare := upPhasePrepare
	stages := upStages
	addNodes := upAddNodes
	pruneNodes := upPruneNodes
	singleMode := upSingleMode
	multiArch := upMultiArch
	mode := upPackageMode

	return func() {
		upPhasePrepare = phasePrepare
		upStages = stages
		upAddNodes = addNodes
		upPruneNodes = pruneNodes
		upSingleMode = singleMode
		upMultiArch = multiArch
		upPackageMode = mode
	}
}

func snapshotEnterpriseIDCheck() func() {
	original := enterpriseIDExistingCluster
	return func() {
		enterpriseIDExistingCluster = original
	}
}

func testEnterpriseIDStatePath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), ".roi-enterprise-id")
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe() error = %v", err)
	}

	os.Stdout = w
	defer func() {
		os.Stdout = oldStdout
	}()

	outputCh := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		outputCh <- buf.String()
	}()

	fn()

	_ = w.Close()
	return <-outputCh
}
