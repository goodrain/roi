# Recover Config Implementation Plan

> **For Claude:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Add `roi recover-config` to reconstruct a usable `cluster.yaml` draft from a live ROI-installed cluster.

**Architecture:** Put live-cluster inspection in `pkg/config/recover` and keep Cobra/file I/O in `cmd/roi`. Use Kubernetes fake clients in tests so recovery behavior is deterministic and does not need a real cluster.

**Tech Stack:** Go 1.24, Cobra, Kubernetes client-go, existing `pkg/config/v1alpha1` YAML helpers.

---

### Task 1: Recovery Package Skeleton

**Files:**
- Create: `pkg/config/recover/recover.go`
- Test: `pkg/config/recover/recover_test.go`

**Step 1: Write the failing test**

Add a test that creates two Kubernetes Nodes and asserts `BuildCluster` returns matching hosts with `changeme` passwords and `root` user.

**Step 2: Run test to verify it fails**

Run:

```bash
/Users/zhangqi/.cache/go1.24.0/bin/go test ./pkg/config/recover
```

Expected: FAIL because the package does not exist.

**Step 3: Write minimal implementation**

Create `Options`, `Result`, and `BuildCluster(ctx, client, opts)` with node-to-host mapping and basic role inference.

**Step 4: Run test to verify it passes**

Run:

```bash
/Users/zhangqi/.cache/go1.24.0/bin/go test ./pkg/config/recover
```

Expected: PASS.

### Task 2: Recover Storage and Rainbond Metadata

**Files:**
- Modify: `pkg/config/recover/recover.go`
- Test: `pkg/config/recover/recover_test.go`

**Step 1: Write failing tests**

Add tests for:

- NFS Deployment env recovery: `NFS_SERVER` and `NFS_PATH`
- default StorageClass fallback when NFS is absent
- Rainbond operator `ENTERPRISE_ID`
- Rainbond version from pod image tag

**Step 2: Run test to verify it fails**

Run:

```bash
/Users/zhangqi/.cache/go1.24.0/bin/go test ./pkg/config/recover
```

Expected: FAIL for missing recovery behavior.

**Step 3: Implement minimal metadata recovery**

Read Deployments in `kube-system` and Pods/Deployments in `rbd-system`. Prefer NFS env when present, otherwise default StorageClass. Extract version from image tags that contain Rainbond component images.

**Step 4: Run test to verify it passes**

Run:

```bash
/Users/zhangqi/.cache/go1.24.0/bin/go test ./pkg/config/recover
```

Expected: PASS.

### Task 3: CLI Command

**Files:**
- Create: `cmd/roi/recover_config.go`
- Modify: `cmd/roi/root.go`
- Test: `cmd/roi/recover_config_test.go`

**Step 1: Write failing tests**

Add tests that:

- root command registers `recover-config`
- command refuses to overwrite existing output without `--overwrite`
- command writes YAML when overwrite is allowed

**Step 2: Run test to verify it fails**

Run:

```bash
/Users/zhangqi/.cache/go1.24.0/bin/go test ./cmd/roi
```

Expected: FAIL because the command is not registered.

**Step 3: Implement CLI**

Add `NewRecoverConfigCommand`, kubeconfig client creation, overwrite checks, YAML writing, and warning output.

**Step 4: Run test to verify it passes**

Run:

```bash
/Users/zhangqi/.cache/go1.24.0/bin/go test ./cmd/roi
```

Expected: PASS.

### Task 4: Documentation and Verification

**Files:**
- Modify: `README.md`

**Step 1: Add usage docs**

Document `roi recover-config` in the CLI section with a short lost-configuration recovery example.

**Step 2: Run verification**

Run:

```bash
/Users/zhangqi/.cache/go1.24.0/bin/go test ./pkg/config/recover ./cmd/roi
/Users/zhangqi/.cache/go1.24.0/bin/go vet ./...
/Users/zhangqi/.cache/go1.24.0/bin/go build ./...
```

Expected: targeted tests, vet, and build pass. Note any unrelated pre-existing `go test ./...` failures separately.

