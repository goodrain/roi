# NFS Provisioner Rerun Recovery Implementation Plan

> **For Claude:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Make a repeated `roi up` recover a failed NFS provisioner install after the NFS server configuration has been fixed.

**Architecture:** Add a pre-Helm recovery helper for installer-owned provisioner resources. It deletes stale root PV/PVC objects before Helm upgrade can fail on immutable NFS fields, and deletes failed provisioner pods so kubelet remounts with the fixed NFS server state.

**Tech Stack:** Go, Kubernetes client-go, Helm SDK, existing NFS provisioner tests.

---

### Task 1: Add Recovery Unit Tests

**Files:**
- Modify: `internal/storage/nfs/provisioner_test.go`

**Step 1:** Add fake-client tests for stale root PV/PVC deletion, failed pod deletion, and matching root PV preservation.

**Step 2:** Run `go test ./internal/storage/nfs -run TestRecoverNFSProvisionerInstallState -count=1`.

**Expected:** FAIL because the recovery helper does not exist yet.

### Task 2: Implement Recovery Helper

**Files:**
- Modify: `internal/storage/nfs/provisioner.go`

**Step 1:** Add constants for the provisioner root PV/PVC names.

**Step 2:** Implement `recoverNFSProvisionerInstallState` using the Kubernetes client.

**Step 3:** Delete non-ready provisioner pods only when there is a mount failure or stale root volume.

**Step 4:** Delete only `pvc-nfs-subdir-external-provisioner` and `pv-nfs-subdir-external-provisioner` when the PV points to a different configured NFS server/path.

### Task 3: Wire Recovery Into Install

**Files:**
- Modify: `internal/storage/nfs/provisioner.go`

**Step 1:** Call recovery after Kubernetes client initialization and value preparation, before Helm install-or-upgrade.

**Step 2:** Log what ROI recovered so reruns are explainable.

### Task 4: Verify

**Commands:**
- `go test ./internal/storage/nfs -run TestRecoverNFSProvisionerInstallState -count=1`
- `go test ./...`
- `go vet ./...`
- `go build ./...`
