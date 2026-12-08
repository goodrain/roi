#!/usr/bin/env bash

set -euo pipefail

OUTPUT_DIR=${OUTPUT_DIR:-.}
IMAGE_DOMAIN=${IMAGE_DOMAIN:-registry.cn-hangzhou.aliyuncs.com}
IMAGE_NAMESPACE=${IMAGE_NAMESPACE:-goodrain}
CTR_BIN=${CTR_BIN:-ctr}
ZSTD_BIN=${ZSTD_BIN:-zstd}
MULTIARCH_NAMESPACE=${MULTIARCH_NAMESPACE:-roi-cnb-multiarch-$$}
MULTIARCH_NAMESPACE_READY=false
image_list=()
CONTAINERD_ADDRESS=${CONTAINERD_ADDRESS:-/run/k3s/containerd/containerd.sock}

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

image_list=(
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/buildkit:v0.35.1-rainbond.1"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/ubuntu-noble-builder:0.0.98-security.1"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/ubuntu-noble-run:0.0.73"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/builder-jammy-full:0.3.613"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/run-jammy-full:0.1.141"
)

output="$OUTPUT_DIR/cnb-images-multiarch.tar.zst"
ctr_root namespaces create "$MULTIARCH_NAMESPACE" >/dev/null 2>&1 || true
MULTIARCH_NAMESPACE_READY=true
for image in "${image_list[@]}"; do
  ctr_namespace images pull --all-platforms "$image"
  ctr_namespace images check "name==$image"
done

mkdir -p "$(dirname "$output")"
ctr_namespace images export --all-platforms - "${image_list[@]}" | "$ZSTD_BIN" -T0 -19 -o "$output"
remove_images
upload_if_enabled "$output" "tos://rainbond-pkg/roi/cnb-images-multiarch.tar.zst"
