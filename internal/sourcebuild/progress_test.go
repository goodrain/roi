package sourcebuild

import "testing"

func TestRenderStepHeader(t *testing.T) {
	t.Parallel()

	got := renderStepHeader(1, 5, "check-cluster")
	want := "[Step 1/5 | CheckCluster] Check cluster status"
	if got != want {
		t.Fatalf("renderStepHeader() = %q, want %q", got, want)
	}
}

func TestDescribeStepLegacyStepsFallbackToDefault(t *testing.T) {
	t.Parallel()

	got := describeStep("deploy-resource-proxy")
	want := stepDescriptor{
		Module: "deploy-resource-proxy",
		Title:  "deploy-resource-proxy",
	}
	if got != want {
		t.Fatalf("describeStep() = %#v, want %#v", got, want)
	}
}

func TestRenderStepSuccess(t *testing.T) {
	t.Parallel()

	got := renderStepSuccess(5, 5, "verify-cnb")
	want := "success: [Step 5/5 | VerifyCNBSetup] Verify CNB setup completed"
	if got != want {
		t.Fatalf("renderStepSuccess() = %q, want %q", got, want)
	}
}
