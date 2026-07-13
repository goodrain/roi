# ROI Recover Config Design

## Goal

Add a first-party ROI command that reconstructs a usable `cluster.yaml` draft from an already installed ROI/RKE2/Rainbond cluster when the original file has been lost.

## User Journey

The operator logs in to an existing cluster master/server node and runs:

```bash
roi recover-config -o cluster.yaml
```

ROI reads the local RKE2 kubeconfig at `/etc/rancher/rke2/rke2.yaml`, inspects the live Kubernetes resources, and writes a `cluster.yaml` draft. The command does not modify the cluster. If the output file already exists, ROI refuses to overwrite it unless `--overwrite` is set.

After generation, the operator edits unrecoverable fields such as SSH passwords and any ambiguous role assignments, then uses the file with existing workflows such as `roi up --add-nodes`, `roi up --prune-nodes`, or delete commands.

## CLI

Add a root subcommand:

```bash
roi recover-config \
  --kubeconfig /etc/rancher/rke2/rke2.yaml \
  --output cluster.yaml \
  --user root \
  --overwrite
```

Defaults:

- `--kubeconfig`: `/etc/rancher/rke2/rke2.yaml`
- `--output`, `-o`: `cluster.yaml`
- `--user`: `root`
- `--overwrite`: false

## Recovery Scope

Recover automatically:

- hosts from Kubernetes Nodes
- `hosts[].name` from node names
- `hosts[].address` and `hosts[].internalAddress` from node InternalIP, falling back to ExternalIP
- `hosts[].user` from `--user`
- `hosts[].password` as `changeme`
- master/worker roles from standard Kubernetes labels
- etcd roles from master/server nodes for the first version
- NFS server and path from the ROI-owned `nfs-subdir-external-provisioner` Deployment environment
- existing StorageClass when ROI NFS is absent and a default StorageClass exists
- Rainbond version from Helm release values or pod images when available
- `roi.enterpriseID` from Rainbond operator environment variable when available

Report warnings for fields that cannot be recovered exactly. Do not invent secrets.

## Architecture

Create `pkg/config/recover` as the recovery library. It accepts a Kubernetes client, builds a `v1alpha1.Cluster`, returns warnings, and writes through the existing YAML marshaling path.

Create `cmd/roi/recover_config.go` for CLI wiring. The command creates the Kubernetes client from kubeconfig, calls the recovery package, checks output overwrite safety, writes YAML, and prints warnings.

## Error Handling

- Missing kubeconfig: return a clear error that the command must run on a server node or receive `--kubeconfig`.
- Existing output file without `--overwrite`: return a clear error.
- No Kubernetes nodes: return an error.
- Partial recovery: write the file and print warnings.

## Testing

Use Go TDD:

- Unit tests with fake Kubernetes clients for node, role, NFS, StorageClass, Rainbond version, and Enterprise ID recovery.
- CLI tests for command registration and overwrite safety.
- Verification with targeted package tests, then `go vet ./...` and `go build ./...`.

