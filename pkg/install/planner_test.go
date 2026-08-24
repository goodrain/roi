package install

import (
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
)

func TestBuildExecutionPlan(t *testing.T) {
	t.Run("cluster missing becomes install", func(t *testing.T) {
		plan := BuildExecutionPlan(&status.ClusterSnapshot{
			Exists: false,
			Nodes:  map[string]status.LiveNode{},
		}, &ConfigDiff{}, nil, nil)

		if plan.Mode != PlanInstall {
			t.Fatalf("plan.Mode = %q, want %q", plan.Mode, PlanInstall)
		}
	})

	t.Run("cluster missing with lifecycle intent becomes blocked", func(t *testing.T) {
		plan := BuildExecutionPlan(&status.ClusterSnapshot{
			Exists: false,
			Nodes:  map[string]status.LiveNode{},
		}, &ConfigDiff{}, []string{"worker-3"}, nil)

		if plan.Mode != PlanBlocked {
			t.Fatalf("plan.Mode = %q, want %q", plan.Mode, PlanBlocked)
		}
		if len(plan.Blockers) == 0 {
			t.Fatal("plan.Blockers = empty, want lifecycle flag blocker for missing cluster")
		}
	})

	t.Run("new nodes only becomes expand", func(t *testing.T) {
		plan := BuildExecutionPlan(testSnapshotWithWorkers(), &ConfigDiff{
			NewNodes: []string{"worker-3"},
		}, []string{"worker-3"}, nil)

		if plan.Mode != PlanExpand {
			t.Fatalf("plan.Mode = %q, want %q", plan.Mode, PlanExpand)
		}
		if len(plan.Items) != 1 || plan.Items[0].Action != "expand" {
			t.Fatalf("plan.Items = %#v, want a single expand action", plan.Items)
		}
	})

	t.Run("no diff becomes resume", func(t *testing.T) {
		plan := BuildExecutionPlan(testSnapshotWithWorkers(), &ConfigDiff{}, nil, nil)

		if plan.Mode != PlanResume {
			t.Fatalf("plan.Mode = %q, want %q", plan.Mode, PlanResume)
		}
	})

	t.Run("new nodes without add request becomes blocked", func(t *testing.T) {
		plan := BuildExecutionPlan(testSnapshotWithWorkers(), &ConfigDiff{
			NewNodes: []string{"worker-3"},
		}, nil, nil)

		if plan.Mode != PlanBlocked {
			t.Fatalf("plan.Mode = %q, want %q", plan.Mode, PlanBlocked)
		}
		if len(plan.Blockers) == 0 {
			t.Fatal("plan.Blockers = empty, want blocker for missing add intent")
		}
	})

	t.Run("removed workers without prune request becomes blocked", func(t *testing.T) {
		plan := BuildExecutionPlan(testSnapshotWithWorkers(), &ConfigDiff{
			RemovedNodes: []string{"worker-2"},
		}, nil, nil)

		if plan.Mode != PlanBlocked {
			t.Fatalf("plan.Mode = %q, want %q", plan.Mode, PlanBlocked)
		}
		if len(plan.Blockers) == 0 {
			t.Fatal("plan.Blockers = empty, want blocker for missing prune intent")
		}
	})

	t.Run("valid prune subset becomes prune with warning for remaining removals", func(t *testing.T) {
		plan := BuildExecutionPlan(testSnapshotWithWorkers(), &ConfigDiff{
			RemovedNodes: []string{"worker-2", "worker-3"},
		}, nil, []string{"worker-2"})

		if plan.Mode != PlanPrune {
			t.Fatalf("plan.Mode = %q, want %q", plan.Mode, PlanPrune)
		}
		if len(plan.Items) != 1 || plan.Items[0].Action != "prune" {
			t.Fatalf("plan.Items = %#v, want a single prune action", plan.Items)
		}
		if len(plan.Warnings) == 0 {
			t.Fatal("plan.Warnings = empty, want warning for unhandled removed worker")
		}
	})

	t.Run("new nodes plus valid prune becomes mixed", func(t *testing.T) {
		plan := BuildExecutionPlan(testSnapshotWithWorkers(), &ConfigDiff{
			NewNodes:     []string{"worker-4"},
			RemovedNodes: []string{"worker-2"},
		}, []string{"worker-4"}, []string{"worker-2"})

		if plan.Mode != PlanMixed {
			t.Fatalf("plan.Mode = %q, want %q", plan.Mode, PlanMixed)
		}
		if len(plan.Items) != 2 {
			t.Fatalf("len(plan.Items) = %d, want 2", len(plan.Items))
		}
	})

	t.Run("explicit prune target may remain in config", func(t *testing.T) {
		plan := BuildExecutionPlan(testSnapshotWithWorkers(), &ConfigDiff{
			ExistingNodes: []string{"worker-2"},
		}, nil, []string{"worker-2"})

		if plan.Mode != PlanPrune {
			t.Fatalf("plan.Mode = %q, want %q", plan.Mode, PlanPrune)
		}
		if len(plan.Items) != 1 || plan.Items[0].Action != "prune" {
			t.Fatalf("plan.Items = %#v, want a single prune action", plan.Items)
		}
	})

	t.Run("unknown live role reports detected role", func(t *testing.T) {
		snapshot := testSnapshotWithWorkers()
		liveNode := snapshot.Nodes["worker-2"]
		liveNode.RKE2Role = "unknown"
		snapshot.Nodes["worker-2"] = liveNode

		plan := BuildExecutionPlan(snapshot, &ConfigDiff{
			ExistingNodes: []string{"worker-2"},
		}, nil, []string{"worker-2"})

		if plan.Mode != PlanBlocked {
			t.Fatalf("plan.Mode = %q, want %q", plan.Mode, PlanBlocked)
		}
		if len(plan.Blockers) != 1 || !strings.Contains(plan.Blockers[0], `detected RKE2 role "unknown"`) {
			t.Fatalf("plan.Blockers = %#v, want detected unknown role", plan.Blockers)
		}
	})

	t.Run("prune target not found live becomes blocked", func(t *testing.T) {
		plan := BuildExecutionPlan(testSnapshotWithWorkers(), &ConfigDiff{
			RemovedNodes: []string{"worker-9"},
		}, nil, []string{"worker-9"})

		if plan.Mode != PlanBlocked {
			t.Fatalf("plan.Mode = %q, want %q", plan.Mode, PlanBlocked)
		}
		if len(plan.Blockers) == 0 {
			t.Fatal("plan.Blockers = empty, want blocker when target is absent live")
		}
	})

	t.Run("server prune target becomes blocked", func(t *testing.T) {
		snapshot := testSnapshotWithWorkers()
		snapshot.Nodes["master-1"] = status.LiveNode{
			Name:       "master-1",
			InternalIP: "10.0.0.10",
			Registered: true,
			Ready:      true,
			RKE2Role:   "server",
		}

		plan := BuildExecutionPlan(snapshot, &ConfigDiff{
			RemovedNodes: []string{"master-1"},
		}, nil, []string{"master-1"})

		if plan.Mode != PlanBlocked {
			t.Fatalf("plan.Mode = %q, want %q", plan.Mode, PlanBlocked)
		}
		if len(plan.Blockers) == 0 {
			t.Fatal("plan.Blockers = empty, want blocker for server prune")
		}
	})

	t.Run("add target not present in config diff becomes blocked", func(t *testing.T) {
		plan := BuildExecutionPlan(testSnapshotWithWorkers(), &ConfigDiff{
			NewNodes: []string{"worker-4"},
		}, []string{"worker-9"}, nil)

		if plan.Mode != PlanBlocked {
			t.Fatalf("plan.Mode = %q, want %q", plan.Mode, PlanBlocked)
		}
		if len(plan.Blockers) == 0 {
			t.Fatal("plan.Blockers = empty, want blocker when add target is invalid")
		}
	})
}

func testSnapshotWithWorkers() *status.ClusterSnapshot {
	return &status.ClusterSnapshot{
		Exists: true,
		Nodes: map[string]status.LiveNode{
			"worker-1": {
				Name:       "worker-1",
				InternalIP: "10.0.0.11",
				Registered: true,
				Ready:      true,
				RKE2Role:   "agent",
			},
			"worker-2": {
				Name:       "worker-2",
				InternalIP: "10.0.0.12",
				Registered: true,
				Ready:      true,
				RKE2Role:   "agent",
			},
			"worker-3": {
				Name:       "worker-3",
				InternalIP: "10.0.0.13",
				Registered: true,
				Ready:      true,
				RKE2Role:   "agent",
			},
		},
	}
}
