package rainbond

import (
	"bytes"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
)

func TestPrintDeploymentStatusOmitsPodDetailsWhenReady(t *testing.T) {
	logger.InitForTest()

	status := &DeploymentStatus{
		Namespace: "rbd-system",
		Version:   version.RainbondVersion,
		Ready:     true,
		Message:   "All 12 pods are ready",
		Pods: []PodStatus{
			{Name: "rbd-api-abc", Status: "Running", Ready: true, Restarts: 0},
			{Name: "rbd-worker-abc", Status: "Running", Ready: true, Restarts: 0},
		},
	}

	var buf bytes.Buffer
	oldOutput := logger.Log.Out
	logger.Log.SetOutput(&buf)
	defer logger.Log.SetOutput(oldOutput)

	PrintDeploymentStatus(status)

	output := buf.String()
	if contains(output, "Pods Status:") {
		t.Fatalf("PrintDeploymentStatus() output = %q, want no pod detail block for ready deployment", output)
	}
	if !contains(output, "Status: All 12 pods are ready") {
		t.Fatalf("PrintDeploymentStatus() output = %q, want status summary", output)
	}
}
