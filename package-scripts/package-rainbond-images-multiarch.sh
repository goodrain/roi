#!/usr/bin/env bash

set -euo pipefail

usage() {
  echo "Usage: $0 <amd64|arm64|all>" >&2
}

if [ "$#" -ne 1 ]; then
  usage
  exit 1
fi

# Default Rainbond version comes from pkg/version/version.go.
if [ -z "${VERSION:-}" ]; then
  SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
  VERSION=$(sed -n 's/^[[:space:]]*RainbondVersion = "\(.*\)"$/\1/p' "${SCRIPT_DIR}/../pkg/version/version.go" 2>/dev/null | head -n 1 || true)
fi
if [ -z "${VERSION}" ]; then
  echo "cannot determine Rainbond version; set VERSION=<vX.Y.Z-release>" >&2
  exit 1
fi
OUTPUT_DIR=${OUTPUT_DIR:-.}
IMAGE_DOMAIN=${IMAGE_DOMAIN:-registry.cn-hangzhou.aliyuncs.com}
IMAGE_NAMESPACE=${IMAGE_NAMESPACE:-goodrain}
CTR_BIN=${CTR_BIN:-ctr}
ZSTD_BIN=${ZSTD_BIN:-zstd}
TOSUTIL_BIN=${TOSUTIL_BIN:-./tosutil}
TOS_ENDPOINT=${TOS_ENDPOINT:-tos-cn-beijing.volces.com}
SKIP_UPLOAD=${SKIP_UPLOAD:-false}
NAMESPACE=${NAMESPACE:-roi-package}
CONTAINERD_ADDRESS=${CONTAINERD_ADDRESS:-/run/k3s/containerd/containerd.sock}
SHORT_VERSION=${VERSION#v}
SHORT_VERSION=${SHORT_VERSION%-release}

arch=$1
case "$arch" in
  amd64|arm64)
    pull_args=(--platform "linux/$arch")
    export_args=(--platform "linux/$arch")
    output_name="rainbond-images-${SHORT_VERSION}-${arch}.tar.zst"
    ;;
  all)
    pull_args=(--all-platforms)
    export_args=(--all-platforms --skip-manifest-json)
    output_name="rainbond-images-${SHORT_VERSION}-multiarch.tar.zst"
    ;;
  *)
    usage
    exit 1
    ;;
esac

for command in "$CTR_BIN" "$ZSTD_BIN"; do
  if ! command -v "$command" >/dev/null 2>&1; then
    echo "Required command not found: $command" >&2
    exit 1
  fi
done

images=(
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rainbond:$VERSION"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rbd-chaos:$VERSION"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rbd-mq:$VERSION"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rainbond-operator:$VERSION"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rbd-worker:$VERSION"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rbd-api:$VERSION"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rbd-init-probe:$VERSION"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rbd-monitor:v2.20.0"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/apisix-ingress-controller:v1.8.4"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/apisix:3.14.1-debian"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/local-path-provisioner:v0.0.30"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/minio:RELEASE.2023-10-24T04-42-36Z"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rbd-db:8.0.19"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/registry:2.6.2"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/alpine:3"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/mysql:8.0.40-debian-12-r5"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/nfs-subdir-external-provisioner:v4.0.2"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/toolbox:v1.0"
)

ctr_root() {
  sudo "$CTR_BIN" --address "$CONTAINERD_ADDRESS" "$@"
}

ctr_images() {
  ctr_root -n "$NAMESPACE" images "$@"
}

remove_images() {
  if [ "${#images[@]}" -eq 0 ]; then
    return 0
  fi
  ctr_images remove --sync "${images[@]}"
  images=()
}

cleanup() {
  remove_images >/dev/null 2>&1 || true
  ctr_root namespaces remove "$NAMESPACE" >/dev/null 2>&1 || true
}
trap cleanup EXIT

upload_tos() {
  local source=$1
  local destination=$2

  if ! command -v "$TOSUTIL_BIN" >/dev/null 2>&1; then
    echo "tosutil is not executable: $TOSUTIL_BIN" >&2
    return 1
  fi

  # Without keys in the environment, use the credentials tosutil already has.
  if [ -n "${TOS_ACCESS_KEY:-}" ] && [ -n "${TOS_SECRET_KEY:-}" ]; then
    "$TOSUTIL_BIN" config -i "$TOS_ACCESS_KEY" -k "$TOS_SECRET_KEY" -e "$TOS_ENDPOINT" -re cn-beijing
  fi
  "$TOSUTIL_BIN" cp "$source" "$destination"
}

if ! ctr_root namespaces ls | grep -q "$NAMESPACE"; then
  ctr_root namespaces create "$NAMESPACE" >/dev/null
fi

for image in "${images[@]}"; do
  echo "Pulling $image"
  ctr_images pull "${pull_args[@]}" "$image"
done

output=$output_name
if [ "$OUTPUT_DIR" != "." ]; then
  output="${OUTPUT_DIR%/}/$output_name"
fi
mkdir -p "$(dirname "$output")"

echo "Exporting $output"
ctr_images export "${export_args[@]}" - "${images[@]}" | "$ZSTD_BIN" -T0 -19 -f -o "$output"
remove_images
echo "Created $output"

if [ "$SKIP_UPLOAD" = "true" ]; then
  echo "Skipping upload of $output"
  exit 0
fi
upload_tos "$output" "tos://rainbond-pkg/roi/$output_name"
