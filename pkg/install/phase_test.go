package install

import "testing"

func TestRenderPhaseHeader(t *testing.T) {
	t.Parallel()

	got := renderPhaseHeader(1, 6, "check")
	want := "[Phase 1/6 | CheckEnvironment] Check environment"
	if got != want {
		t.Fatalf("renderPhaseHeader() = %q, want %q", got, want)
	}
}

func TestRenderPhaseSuccess(t *testing.T) {
	t.Parallel()

	got := renderPhaseSuccess(2, 6, "rke2")
	want := "success: [Phase 2/6 | InstallRKE2] Install Kubernetes completed"
	if got != want {
		t.Fatalf("renderPhaseSuccess() = %q, want %q", got, want)
	}
}

func TestRenderPhaseFailure(t *testing.T) {
	t.Parallel()

	got := renderPhaseFailure(3, 6, "storage-nfs-provisioner", "nfs provisioner failed")
	want := "failed: [Phase 3/6 | InstallNFSProvisioner] Install NFS provisioner failed: nfs provisioner failed"
	if got != want {
		t.Fatalf("renderPhaseFailure() = %q, want %q", got, want)
	}
}
