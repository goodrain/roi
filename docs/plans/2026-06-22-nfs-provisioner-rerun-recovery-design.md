# NFS Provisioner Rerun Recovery Design

## Goal

When an NFS provisioner install fails because the provisioner pod cannot mount the configured NFS export, a later `roi up` should recover installer-owned provisioner resources and continue once the NFS server configuration has been fixed.

## Scope

The recovery is limited to the `nfs-subdir-external-provisioner` Helm release and its root PV/PVC. It must not delete application PVCs or PVs created for workloads.

## Approach

During NFS provisioner installation, ROI already runs Helm install-or-upgrade and then waits for the deployment to become ready. The new behavior adds a recovery pass before the wait:

1. Inspect the installer-owned root PV and PVC for the provisioner.
2. If the root PV points at a different NFS server or share path than the current cluster config, delete only that root PV/PVC so Helm can recreate them with the new values.
3. Delete any existing non-ready provisioner pods so kubelet retries the mount after the user's NFS server fix.
4. Run Helm install-or-upgrade again after recovery, then wait for readiness with the existing event reporting.

If the NFS server still denies the mount, ROI should fail with the existing clear diagnostics. Recovery should be idempotent so rerunning `roi up` is safe.

## Testing

Add unit tests around the recovery helper using Kubernetes fake clients:

- stale root PV/PVC are deleted when the configured NFS server/path changes;
- non-ready provisioner pods are deleted to force remount;
- matching root PV/PVC are preserved.

Then run `go test ./...`, `go vet ./...`, and `go build ./...`.
