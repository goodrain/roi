package install

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/cluster/status"
)

func BuildExecutionPlan(snapshot *status.ClusterSnapshot, diff *ConfigDiff, addTargets, pruneTargets []string) *ExecutionPlan {
	if snapshot == nil {
		snapshot = &status.ClusterSnapshot{Nodes: map[string]status.LiveNode{}}
	}
	if snapshot.Nodes == nil {
		snapshot.Nodes = map[string]status.LiveNode{}
	}
	if diff == nil {
		diff = &ConfigDiff{}
	}

	addTargets = compactNodeNames(addTargets)
	pruneTargets = compactNodeNames(pruneTargets)
	plan := &ExecutionPlan{}

	if !snapshot.Exists {
		if len(addTargets) > 0 || len(pruneTargets) > 0 {
			plan.Mode = PlanBlocked
			plan.Blockers = []string{
				"lifecycle flags require an existing live cluster",
			}
			return plan
		}
		plan.Mode = PlanInstall
		plan.Items = []PlanItem{
			{
				Action: "install",
				Risk:   "safe",
				Reason: "cluster does not exist",
			},
		}
		return plan
	}

	if len(diff.NewNodes) > 0 && len(addTargets) == 0 {
		plan.Mode = PlanBlocked
		plan.Blockers = []string{
			fmt.Sprintf("config adds nodes %v but --add-nodes was not provided", diff.NewNodes),
		}
		return plan
	}

	if len(diff.RemovedNodes) > 0 && len(pruneTargets) == 0 {
		plan.Mode = PlanBlocked
		plan.Blockers = []string{
			fmt.Sprintf("config removes nodes %v but --prune-nodes was not provided", diff.RemovedNodes),
		}
		return plan
	}

	plan.Blockers = append(plan.Blockers, validateAddTargets(diff, addTargets)...)
	plan.Blockers = append(plan.Blockers, validatePruneTargets(snapshot, diff, pruneTargets)...)
	if len(plan.Blockers) > 0 {
		plan.Mode = PlanBlocked
		return plan
	}

	plan.Warnings = warnForUnhandledRemovedNodes(diff.RemovedNodes, pruneTargets)

	switch {
	case len(addTargets) > 0 && len(pruneTargets) > 0:
		plan.Mode = PlanMixed
		plan.Items = []PlanItem{
			{Action: "expand", Nodes: cloneStrings(addTargets), Risk: "safe", Reason: "explicit node add requested"},
			{Action: "prune", Nodes: cloneStrings(pruneTargets), Risk: "destructive", Reason: "explicit worker prune requested"},
		}
	case len(addTargets) > 0:
		plan.Mode = PlanExpand
		plan.Items = []PlanItem{
			{Action: "expand", Nodes: cloneStrings(addTargets), Risk: "safe", Reason: "explicit node add requested"},
		}
	case len(pruneTargets) > 0:
		plan.Mode = PlanPrune
		plan.Items = []PlanItem{
			{Action: "prune", Nodes: cloneStrings(pruneTargets), Risk: "destructive", Reason: "explicit worker prune requested"},
		}
	default:
		plan.Mode = PlanResume
		plan.Items = []PlanItem{
			{Action: "resume", Risk: "safe", Reason: "cluster exists and no node-set changes were requested"},
		}
	}

	return plan
}

func validateAddTargets(diff *ConfigDiff, addTargets []string) []string {
	blockers := make([]string, 0)

	for _, nodeName := range addTargets {
		if containsString(diff.ExistingNodes, nodeName) {
			blockers = append(blockers, fmt.Sprintf("add target %q is already present in the live cluster", nodeName))
			continue
		}
		if !containsString(diff.NewNodes, nodeName) {
			blockers = append(blockers, fmt.Sprintf("add target %q is not part of the current config/live new-node diff", nodeName))
		}
	}

	return blockers
}

func validatePruneTargets(snapshot *status.ClusterSnapshot, _ *ConfigDiff, pruneTargets []string) []string {
	blockers := make([]string, 0)

	for _, nodeName := range pruneTargets {
		liveNode, ok := snapshot.Nodes[nodeName]
		if !ok {
			blockers = append(blockers, fmt.Sprintf("prune target %q was not found in the live cluster", nodeName))
			continue
		}

		switch liveNode.RKE2Role {
		case "agent":
			// Explicit --prune-nodes intent is sufficient even while the node
			// remains in cluster.yaml. Its host credentials are needed for cleanup.
		case "server":
			blockers = append(blockers, fmt.Sprintf("prune target %q is an RKE2 server node; only worker agent nodes can be pruned", nodeName))
		default:
			blockers = append(blockers, fmt.Sprintf("prune target %q could not be verified as a worker agent (detected RKE2 role %q); check the target SSH address and rke2-agent service", nodeName, liveNode.RKE2Role))
		}
	}

	return blockers
}

func warnForUnhandledRemovedNodes(removedNodes, pruneTargets []string) []string {
	warnings := make([]string, 0)
	for _, nodeName := range removedNodes {
		if containsString(pruneTargets, nodeName) {
			continue
		}
		warnings = append(warnings, fmt.Sprintf("node %q remains removed in config but was not selected for pruning in this run", nodeName))
	}
	return warnings
}

func compactNodeNames(nodes []string) []string {
	if len(nodes) == 0 {
		return nil
	}

	out := make([]string, 0, len(nodes))
	seen := make(map[string]struct{})
	for _, node := range nodes {
		if node == "" {
			continue
		}
		if _, ok := seen[node]; ok {
			continue
		}
		seen[node] = struct{}{}
		out = append(out, node)
	}
	return out
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func cloneStrings(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, len(items))
	copy(out, items)
	return out
}
