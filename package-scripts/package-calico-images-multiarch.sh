#!/usr/bin/env bash

set -euo pipefail

usage() {
  echo "Usage: $0 <amd64|arm64|all>" >&2
}

if [ "$#" -ne 1 ]; then
  usage
  exit 1
fi

arch=$1
case "$arch" in
  amd64|arm64)
    pull_args=(--platform "linux/$arch")
    export_args=(--platform "linux/$arch")
    output="rke2-images-calico.linux-$arch.tar.zst"
    ;;
  all)
    pull_args=(--all-platforms)
    export_args=(--all-platforms --skip-manifest-json)
    output="rke2-images-calico-multiarch.tar.zst"
    ;;
  *)
    usage
    exit 1
    ;;
esac

for command in ctr zstd; do
  if ! command -v "$command" >/dev/null 2>&1; then
    echo "Required command not found: $command" >&2
    exit 1
  fi
done

namespace="roi-package"
containerd_address="/run/containerd/containerd.sock"

images=(
  "docker.io/rancher/mirrored-calico-operator:v1.34.3"
  "docker.io/rancher/mirrored-calico-ctl:v3.28.1"
  "docker.io/rancher/mirrored-calico-kube-controllers:v3.28.1"
  "docker.io/rancher/mirrored-calico-typha:v3.28.1"
  "docker.io/rancher/mirrored-calico-node:v3.28.1"
  "docker.io/rancher/mirrored-calico-pod2daemon-flexvol:v3.28.1"
  "docker.io/rancher/mirrored-calico-cni:v3.28.1"
  "docker.io/rancher/mirrored-calico-apiserver:v3.28.1"
  "docker.io/rancher/mirrored-calico-csi:v3.28.1"
  "docker.io/rancher/mirrored-calico-node-driver-registrar:v3.28.1"
  # Hygon compatibility set: Calico 3.26.3 / Operator 1.30.7.
  # CSI is disabled by kubeletVolumePluginPath=None in the RKE2 chart config.
  "docker.io/rancher/mirrored-calico-operator:v1.30.7"
  "docker.io/rancher/mirrored-calico-ctl:v3.26.3"
  "docker.io/rancher/mirrored-calico-kube-controllers:v3.26.3"
  "docker.io/rancher/mirrored-calico-typha:v3.26.3"
  "docker.io/rancher/mirrored-calico-node:v3.26.3"
  "docker.io/rancher/mirrored-calico-pod2daemon-flexvol:v3.26.3"
  "docker.io/rancher/mirrored-calico-cni:v3.26.3"
  "docker.io/rancher/mirrored-calico-apiserver:v3.26.3"
)

ctr_root() {
  sudo ctr --address "$containerd_address" "$@"
}

ctr_images() {
  ctr_root -n "$namespace" images "$@"
}

cleanup() {
  ctr_images remove --sync "${images[@]}" >/dev/null 2>&1 || true
  ctr_root namespaces remove "$namespace" >/dev/null 2>&1 || true
}

if ! ctr_root namespaces ls | grep -q "$namespace"; then
  ctr_root namespaces create "$namespace" >/dev/null
fi

for image in "${images[@]}"; do
  echo "Pulling $image"
  ctr_images pull "${pull_args[@]}" "$image"
  ctr_images check "name==$image"
done

echo "Exporting $output"
ctr_images export "${export_args[@]}" - "${images[@]}" | zstd -T0 -19 -f -o "$output"
cleanup
echo "Created $output"
