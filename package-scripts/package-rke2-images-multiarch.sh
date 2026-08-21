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
    output="rke2-images.linux-$arch.tar.zst"
    ;;
  all)
    pull_args=(--all-platforms)
    export_args=(--all-platforms --skip-manifest-json)
    output="rke2-images-multiarch.tar.zst"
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
  "docker.io/rancher/rke2-runtime:v1.30.4-rke2r1"
  "docker.io/rancher/hardened-kubernetes:v1.30.4-rke2r1-build20240815"
  "docker.io/rancher/hardened-coredns:v1.11.1-build20240305"
  "docker.io/rancher/hardened-cluster-autoscaler:v1.8.10-build20240124"
  "docker.io/rancher/hardened-dns-node-cache:1.22.28-build20240125"
  "docker.io/rancher/hardened-etcd:v3.5.13-k3s1-build20240531"
  "docker.io/rancher/hardened-k8s-metrics-server:v0.7.1-build20240401"
  "docker.io/rancher/hardened-addon-resizer:1.8.20-build20240410"
  "docker.io/rancher/klipper-helm:v0.8.4-build20240523"
  "docker.io/rancher/klipper-lb:v0.4.9"
  "docker.io/rancher/mirrored-pause:3.6"
  "docker.io/rancher/mirrored-ingress-nginx-kube-webhook-certgen:v1.4.1"
  "docker.io/rancher/nginx-ingress-controller:v1.10.4-hardened2"
  "docker.io/rancher/rke2-cloud-provider:v1.29.3-build20240515"
  "docker.io/rancher/mirrored-sig-storage-snapshot-controller:v6.2.1"
  "docker.io/rancher/mirrored-sig-storage-snapshot-validation-webhook:v6.2.2"
  "docker.io/rancher/hardened-calico:v3.28.1-build20240806"
  "docker.io/rancher/hardened-flannel:v0.25.5-build20240801"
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
