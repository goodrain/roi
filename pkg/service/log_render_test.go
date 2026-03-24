package service

import "testing"

func TestRenderComponentHeader(t *testing.T) {
	t.Parallel()

	got := renderComponentHeader("InstallHelm", "Install Helm")
	want := "[InstallHelm] Install Helm"
	if got != want {
		t.Fatalf("renderComponentHeader() = %q, want %q", got, want)
	}
}

func TestRenderComponentSuccess(t *testing.T) {
	t.Parallel()

	got := renderComponentSuccess("InstallRainbond", "Rainbond platform installed successfully")
	want := "success: [InstallRainbond] Rainbond platform installed successfully"
	if got != want {
		t.Fatalf("renderComponentSuccess() = %q, want %q", got, want)
	}
}

func TestRenderKubernetesWaitLine(t *testing.T) {
	t.Parallel()

	got := renderKubernetesWaitLine("master1", 1, 10)
	want := "message: [master1] waiting for Kubernetes to be ready (1/10 checks elapsed)"
	if got != want {
		t.Fatalf("renderKubernetesWaitLine() = %q, want %q", got, want)
	}
}
