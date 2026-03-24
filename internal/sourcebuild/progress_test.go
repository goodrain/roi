package sourcebuild

import "testing"

func TestRenderStepHeader(t *testing.T) {
	t.Parallel()

	got := renderStepHeader(1, 11, "check-cluster")
	want := "[Step 1/11 | CheckCluster] Check cluster status"
	if got != want {
		t.Fatalf("renderStepHeader() = %q, want %q", got, want)
	}
}

func TestRenderStepSuccess(t *testing.T) {
	t.Parallel()

	got := renderStepSuccess(9, 11, "deploy-resource-proxy")
	want := "success: [Step 9/11 | DeployResourceProxy] Deploy rbd-resource-proxy completed"
	if got != want {
		t.Fatalf("renderStepSuccess() = %q, want %q", got, want)
	}
}
