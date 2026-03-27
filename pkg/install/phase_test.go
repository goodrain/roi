package install

import "testing"

func TestRenderPhaseHeader(t *testing.T) {
	t.Parallel()

	got := renderPhaseHeader(1, 5, "prepare")
	want := "[Phase 1/5 | PrepareEnvironment] Prepare environment"
	if got != want {
		t.Fatalf("renderPhaseHeader() = %q, want %q", got, want)
	}
}

func TestRenderPhaseSuccess(t *testing.T) {
	t.Parallel()

	got := renderPhaseSuccess(2, 5, "rke2")
	want := "success: [Phase 2/5 | InstallRKE2] Install Kubernetes completed"
	if got != want {
		t.Fatalf("renderPhaseSuccess() = %q, want %q", got, want)
	}
}

func TestRenderPhaseFailure(t *testing.T) {
	t.Parallel()

	got := renderPhaseFailure(3, 5, "storage-nfs-provisioner", "nfs provisioner failed")
	want := "failed: [Phase 3/5 | InstallNFSProvisioner] Install NFS provisioner failed: nfs provisioner failed"
	if got != want {
		t.Fatalf("renderPhaseFailure() = %q, want %q", got, want)
	}
}
