package diagnostics

import (
	"errors"
	"strings"
	"testing"
)

func TestStageDisplayName(t *testing.T) {
	t.Parallel()

	cases := []struct {
		stage Stage
		want  string
	}{
		{StageInstallScript, "install script"},
		{StageStartService, "start service"},
		{StageWaitServiceActive, "wait service active"},
		{StageWaitAPIReady, "wait api-server"},
		{StageWaitKubeSystemPods, "kube-system pods startup"},
		{StageWaitNodeRegistered, "wait node registered"},
		{StageWaitNodeReady, "wait node ready"},
		{StageWaitClusterReady, "wait cluster ready"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(string(tc.stage), func(t *testing.T) {
			t.Parallel()
			if got := tc.stage.DisplayName(); got != tc.want {
				t.Fatalf("DisplayName() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestContextStepName(t *testing.T) {
	t.Parallel()

	ctx := Context{
		Operation: OperationAddNode,
		Role:      RoleAgent,
		Host:      "worker-1",
		StepTitle: "Install worker",
	}

	if ctx.StepName() != "Install worker" {
		t.Fatalf("StepName() = %q, want %q", ctx.StepName(), "Install worker")
	}
}

func TestDiagnosticErrorError(t *testing.T) {
	t.Parallel()

	root := errors.New("timeout waiting for nodes to be ready")
	ctx := Context{Host: "master1"}
	err := Wrap(root, StageWaitClusterReady, ctx, nil)
	if err == nil {
		t.Fatal("Wrap() returned nil error")
	}

	msg := err.Error()
	if !strings.Contains(msg, "wait cluster ready") {
		t.Fatalf("Error() = %q, want stage name", msg)
	}
	if !strings.Contains(msg, root.Error()) {
		t.Fatalf("Error() = %q, want wrapped error text", msg)
	}
}
