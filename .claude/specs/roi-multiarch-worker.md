# ROI Multiarch Worker Implementation Specification

Design: `docs/plans/2026-08-02-multiarch-worker-install-design.md`

## Commit 1: Multiarch artifact selection and validation

- Add `--arch all` manifests without changing existing amd64/arm64 outputs.
- Add `roi up --multiarch`, propagate the option, and reject `--single` conflicts.
- Introduce one shared architecture policy: server nodes are the union of master and etcd; only worker-only nodes may be heterogeneous.
- Enforce the policy during prepare before remediation or installation.

## Commit 2: RKE2 heterogeneous installation and expansion

- Prepare both RKE2 binary/checksum pairs and the two multiarch bootstrap image archives.
- Send native binaries per node, but send image archives only to the bootstrap server's RKE2 image preload directory.
- Extend live cluster status with Kubernetes architecture and authoritative server role facts.
- Validate existing plus new nodes before add-node artifact preparation.

## Commit 3: CNB heterogeneous chaos nodes

- Detect chaos node architecture remotely and require `sourcebuild --multiarch` for mixed groups.
- Send one multiarch image archive to all chaos nodes and dependencies by node architecture.
- Import all platforms and directly push the archive's OCI Index from one publisher node.
- Preserve single-arch compatibility and dependency idempotency.

## Commit 4: Multiarch package scripts

- Add reusable containerd-based all-platform pull/export helpers under `package-scripts`.
- Add RKE2, Rainbond, and CNB wrapper scripts with the filenames expected by ROI.
- Keep existing single-architecture scripts compatible.

Every task follows red-green-refactor. Every commit requires `go test ./...`, `go vet ./...`, and `go build ./...`; shell changes also require `bash -n`.
