package rke2

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/rke2/diagnostics"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
)

// NodeReadiness describes whether a node is registered in the cluster and whether it is Ready.
type NodeReadiness struct {
	Registered bool
	Ready      bool
}

// GetNodeReadiness returns registration and Ready information for the target nodes from the cluster view.
func GetNodeReadiness(conn Connection, nodeNames []string) (map[string]NodeReadiness, error) {
	readiness := make(map[string]NodeReadiness, len(nodeNames))
	if len(nodeNames) == 0 {
		return readiness, nil
	}

	targets := make(map[string]struct{}, len(nodeNames))
	for _, nodeName := range nodeNames {
		targets[nodeName] = struct{}{}
	}

	kubectlCmd := fmt.Sprintf("%s/kubectl --kubeconfig %s get nodes --no-headers", RKE2BinDir, RKE2KubeconfigFile)
	stdout, _, err := conn.RunCommand(kubectlCmd)
	if err != nil {
		return nil, err
	}

	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 {
			continue
		}
		nodeName := fields[0]
		if _, ok := targets[nodeName]; !ok {
			continue
		}
		status := fields[1]
		readiness[nodeName] = NodeReadiness{
			Registered: true,
			Ready:      strings.Contains(status, "Ready") && !strings.Contains(status, "NotReady"),
		}
	}

	return readiness, nil
}

// RenderWorkerFailureReports renders failure summaries for worker nodes that are still not Ready from the cluster view.
func RenderWorkerFailureReports(clusterConn Connection, workers []*v1alpha1.HostConfig, connect func(*v1alpha1.HostConfig) (Connection, error), stepTitle string) ([]string, error) {
	workerNames := make([]string, 0, len(workers))
	for _, worker := range workers {
		workerNames = append(workerNames, worker.Name)
	}

	readiness, err := GetNodeReadiness(clusterConn, workerNames)
	if err != nil {
		return nil, err
	}

	reports := make([]string, 0, len(workers))
	for _, worker := range workers {
		state := readiness[worker.Name]
		if state.Registered && state.Ready {
			continue
		}

		stage := diagnostics.StageWaitNodeRegistered
		if state.Registered {
			stage = diagnostics.StageWaitNodeReady
		}

		ctx := diagnostics.Context{
			Operation: diagnostics.OperationUp,
			Role:      diagnostics.RoleAgent,
			Host:      worker.Name,
			User:      worker.User,
			Address:   worker.Address,
			StepTitle: stepTitle,
		}

		nodeConn, err := connect(worker)
		if err != nil {
			diag := &diagnostics.Diagnosis{
				Stage:         stage,
				EvidenceLines: []string{fmt.Sprintf("diagnostic_connect_error=%v", err)},
				WhatToCheck: []string{
					"Confirm SSH connectivity to the worker node.",
					"Check the worker network route and credentials.",
				},
			}
			reports = append(reports, diagnostics.RenderFailureSummary(ctx, diag))
			continue
		}

		snap, _ := diagnostics.CollectAgentSnapshot(nodeConn, ctx)
		snap.NodeRegistered = state.Registered
		snap.NodeReady = state.Ready

		diag := diagnostics.ClassifyFailure(stage, ctx, snap)
		diag.DetailCommands = diagnostics.BuildDetailCommands(ctx, RKE2AgentService)
		reports = append(reports, diagnostics.RenderFailureSummary(ctx, diag))
	}

	return reports, nil
}
