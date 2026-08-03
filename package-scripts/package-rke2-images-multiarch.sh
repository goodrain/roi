#!/usr/bin/env bash

set -euo pipefail

# Usage: VERSION=v1.30.4+rke2r1 ./package-rke2-images-multiarch.sh
# Image list source:
#   rke2-images.linux-amd64.txt and rke2-images.linux-arm64.txt from
#   https://github.com/rancher/rke2/releases/tag/v1.30.4%2Brke2r1

EMBEDDED_RKE2_VERSION=v1.30.4+rke2r1
VERSION=${VERSION:-$EMBEDDED_RKE2_VERSION}
OUTPUT_DIR=${OUTPUT_DIR:-.}
CTR_BIN=${CTR_BIN:-ctr}
ZSTD_BIN=${ZSTD_BIN:-zstd}
MULTIARCH_NAMESPACE=${MULTIARCH_NAMESPACE:-roi-rke2-multiarch-$$}
MULTIARCH_NAMESPACE_READY=false
image_list=()
CONTAINERD_ADDRESS=${CONTAINERD_ADDRESS:-/run/k3s/containerd/containerd.sock}

if [ "$VERSION" != "$EMBEDDED_RKE2_VERSION" ]; then
  echo "embedded RKE2 image list only supports $EMBEDDED_RKE2_VERSION, got $VERSION" >&2
  exit 1
fi

ctr_root() {
  if [ -n "${CONTAINERD_ADDRESS:-}" ]; then
    "$CTR_BIN" --address "$CONTAINERD_ADDRESS" "$@"
    return
  fi
  "$CTR_BIN" "$@"
}

ctr_namespace() {
  ctr_root -n "$MULTIARCH_NAMESPACE" "$@"
}

remove_images() {
  if [ "${#image_list[@]}" -eq 0 ]; then
    return 0
  fi
  ctr_namespace images remove --sync "${image_list[@]}"
  image_list=()
}

cleanup() {
  if [ "$MULTIARCH_NAMESPACE_READY" = true ]; then
    remove_images >/dev/null 2>&1 || true
    ctr_root namespaces remove "$MULTIARCH_NAMESPACE" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

upload_if_enabled() {
  local source=$1
  local destination=$2
  local UPLOAD_MULTIARCH=true
  if [ "${UPLOAD_MULTIARCH:-false}" != true ]; then
    return 0
  fi

  : "${TOS_ACCESS_KEY:?TOS_ACCESS_KEY is required when UPLOAD_MULTIARCH=true}"
  : "${TOS_SECRET_KEY:?TOS_SECRET_KEY is required when UPLOAD_MULTIARCH=true}"
  local tosutil_bin=${TOSUTIL_BIN:-./tosutil}
  if [ ! -x "$tosutil_bin" ]; then
    echo "tosutil is not executable: $tosutil_bin" >&2
    return 1
  fi

  "$tosutil_bin" config -i "$TOS_ACCESS_KEY" -k "$TOS_SECRET_KEY" -e tos-cn-beijing.volces.com -re cn-beijing
  "$tosutil_bin" cp "$source" "$destination"
}

# The amd64 and arm64 release files contain the same 18 multiarch references.
image_list=(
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

output="$OUTPUT_DIR/rke2-images-multiarch.tar.zst"
ctr_root namespaces create "$MULTIARCH_NAMESPACE" >/dev/null 2>&1 || true
MULTIARCH_NAMESPACE_READY=true
for image in "${image_list[@]}"; do
  ctr_namespace images pull --all-platforms "$image"
  ctr_namespace images check "name==$image"
done

mkdir -p "$(dirname "$output")"
ctr_namespace images export --all-platforms --platform linux/arm64 - "${image_list[@]}" | "$ZSTD_BIN" -T0 -19 -o "$output"
remove_images
upload_if_enabled "$output" "tos://rainbond-pkg/rke2/releases/download/${VERSION}/rke2-images-multiarch.tar.zst"
