package preflight

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

func resourceValidatorForTest(t *testing.T, cluster *v1alpha1.Cluster, manager *fakeSSHManager) Validator {
	t.Helper()
	runner := NewRunner(&scope.ClusterScope{Cluster: cluster, SSHManager: manager})
	for _, validator := range runner.validators {
		if validator.Name() == "resources" {
			return validator
		}
	}
	t.Fatal("prepare must register resource validation before installation")
	return nil
}

func resourceCommandsForTest(cpu, memoryKiB string) map[string]fakeCommandResult {
	return map[string]fakeCommandResult{
		"nproc": {stdout: cpu + "\n"},
		"awk '/^MemTotal:/ {print $2}' /proc/meminfo": {stdout: memoryKiB + "\n"},
	}
}

func TestResourceValidatorAppliesMinimumAndRecommendedThresholds(t *testing.T) {
	for _, tc := range []struct {
		name, cpu, memoryKiB string
		blockers, warnings   int
	}{
		{"2C4Gi blocks both", "2", "4194304", 2, 0},
		{"CPU below minimum", "2", "8388608", 1, 0},
		{"one KiB below minimum", "4", "6291455", 1, 0},
		{"minimum allows with warnings", "3", "6291456", 0, 2},
		{"CPU below recommended", "3", "8388608", 0, 1},
		{"memory below recommended", "4", "7340032", 0, 1},
		{"one KiB below recommended", "4", "8388607", 0, 1},
		{"recommended", "4", "8388608", 0, 0},
		{"larger node", "8", "33554432", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager := &fakeSSHManager{connections: map[string]*fakeSSHConnection{
				"node1": {alive: true, results: resourceCommandsForTest(tc.cpu, tc.memoryKiB)},
			}}
			report := NewReport()
			if err := resourceValidatorForTest(t, validPreflightCluster(), manager).Validate(report); err != nil {
				t.Fatal(err)
			}
			if len(report.Blockers) != tc.blockers || len(report.Warnings) != tc.warnings {
				t.Fatalf("blockers=%v, warnings=%v; want %d and %d", report.Blockers, report.Warnings, tc.blockers, tc.warnings)
			}
			for _, finding := range append(report.Blockers, report.Warnings...) {
				if finding.Host != "node1" || !strings.Contains(finding.Message, "recommended:") {
					t.Fatalf("finding must identify the node and resource threshold: %+v", finding)
				}
			}
		})
	}
}

func TestResourceWarningsAllowPrepareToContinue(t *testing.T) {
	logger.InitForTest()
	commands := withCommandOverrides(healthyPrepareCommands(), resourceCommandsForTest("3", "6291456"))
	manager := &fakeSSHManager{connections: map[string]*fakeSSHConnection{
		"node1": {alive: true, results: commands},
	}}
	runner := withHealthyDiskIO(t, NewRunner(&scope.ClusterScope{Cluster: validPreflightCluster(), SSHManager: manager}))
	order := []string{}
	runner.remediators = []Remediator{fakeRemediator{name: "continue", order: &order}}
	report, err := runner.Run()
	if err != nil || report.HasBlockers() || len(report.Warnings) != 2 || len(order) != 1 {
		t.Fatalf("err=%v, report=%+v, remediation=%v", err, report, order)
	}
}

func TestResourceValidatorBlocksUnreadableOrInvalidResources(t *testing.T) {
	for _, command := range []string{"nproc", "awk '/^MemTotal:/ {print $2}' /proc/meminfo"} {
		for _, result := range []fakeCommandResult{
			{err: errors.New("inspection failed")},
			{stdout: ""}, {stdout: "unknown"}, {stdout: "0"}, {stdout: "-1"},
			{stdout: "9999999999999999999999999999999"},
		} {
			t.Run(fmt.Sprintf("%s/%s/%v", command, result.stdout, result.err), func(t *testing.T) {
				commands := resourceCommandsForTest("4", "8388608")
				commands[command] = result
				manager := &fakeSSHManager{connections: map[string]*fakeSSHConnection{
					"node1": {alive: true, results: commands},
				}}
				report := NewReport()
				if err := resourceValidatorForTest(t, validPreflightCluster(), manager).Validate(report); err != nil {
					t.Fatal(err)
				}
				if len(report.Blockers) != 1 || report.Blockers[0].Host != "node1" {
					t.Fatalf("expected a node-specific inspection blocker: %+v", report)
				}
			})
		}
	}
}

func TestResourceValidatorChecksAllKubernetesNodesAndSkipsDedicatedNFS(t *testing.T) {
	cluster := validPreflightCluster()
	cluster.Hosts = append(cluster.Hosts, v1alpha1.HostConfig{Name: "worker1"}, v1alpha1.HostConfig{Name: "nfs1"})
	cluster.RoleGroups.Worker = []string{"worker1"}
	cluster.RoleGroups.NFSServer = []string{"nfs1"}
	manager := &fakeSSHManager{connections: map[string]*fakeSSHConnection{
		"node1":   {alive: true, results: resourceCommandsForTest("2", "8388608")},
		"worker1": {alive: true, results: resourceCommandsForTest("4", "4194304")},
	}}
	report := NewReport()
	if err := resourceValidatorForTest(t, cluster, manager).Validate(report); err != nil {
		t.Fatal(err)
	}
	if len(report.Blockers) != 2 || report.Blockers[0].Host != "node1" || report.Blockers[1].Host != "worker1" {
		t.Fatalf("must report both Kubernetes nodes without inspecting the dedicated NFS node: %+v", report.Blockers)
	}
}

func TestResourceValidatorBlocksConnectionFailure(t *testing.T) {
	manager := &fakeSSHManager{connectErrs: map[string]error{"node1": errors.New("unreachable")}}
	report := NewReport()
	if err := resourceValidatorForTest(t, validPreflightCluster(), manager).Validate(report); err != nil {
		t.Fatal(err)
	}
	if len(report.Blockers) != 1 || !strings.Contains(report.Blockers[0].Message, "unreachable") {
		t.Fatalf("expected connection blocker: %+v", report.Blockers)
	}
}

func TestResourceBlockerStopsPrepareBeforeRemediation(t *testing.T) {
	logger.InitForTest()
	commands := withCommandOverrides(healthyPrepareCommands(), resourceCommandsForTest("2", "8388608"))
	manager := &fakeSSHManager{connections: map[string]*fakeSSHConnection{
		"node1": {alive: true, results: commands},
	}}
	runner := withHealthyDiskIO(t, NewRunner(&scope.ClusterScope{Cluster: validPreflightCluster(), SSHManager: manager}))
	order := []string{}
	runner.remediators = []Remediator{fakeRemediator{name: "must-not-run", order: &order}}
	report, err := runner.Run()
	if err == nil || !report.HasHardBlockers() || len(order) != 0 {
		t.Fatalf("err=%v, blockers=%+v, remediation=%v", err, report.Blockers, order)
	}
}
