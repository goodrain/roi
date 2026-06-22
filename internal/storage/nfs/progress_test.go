package nfs

import (
	"strings"
	"testing"
)

func TestRenderProvisionerWaitLinesShowsFailedMountEvent(t *testing.T) {
	t.Parallel()

	lines := renderProvisionerWaitLines(&ProvisionerStatus{
		Namespace:        "kube-system",
		ReadyReplicas:    0,
		ExpectedReplicas: 1,
		Pods: []ProvisionerPodStatus{
			{
				Name:    "nfs-subdir-external-provisioner-abc",
				Node:    "worker-2",
				Status:  "Pending",
				Reason:  "FailedMount",
				Message: "MountVolume.SetUp failed for volume \"pv-nfs-subdir-external-provisioner\" : mount.nfs: access denied by server while mounting 192.168.77.120:/fs/1000/nfs/rainbond-nfs",
			},
		},
	})

	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		"message: [kube-system] waiting for NFS provisioner (0/1 ready): nfs-subdir-external-provisioner-abc@worker-2(FailedMount)",
		"message: [kube-system] recent event: nfs-subdir-external-provisioner-abc: MountVolume.SetUp failed for volume \"pv-nfs-subdir-external-provisioner\" : mount.nfs: access denied by server while mounting 192.168.77.120:/fs/1000/nfs/rainbond-nfs",
		"message: [kube-system] possible cause: NFS server denied the mount request",
		"message: [kube-system] check: verify /etc/exports allows all Kubernetes node IPs, run exportfs -ra on the NFS server, then test mount from the blocked node with mount -t nfs -o nolock,vers=3 <server>:<path> /mnt",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got lines=%q, want substring %q", joined, want)
		}
	}
}
