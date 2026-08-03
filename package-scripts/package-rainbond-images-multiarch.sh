#!/usr/bin/env bash

set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=lib/multiarch-images.sh
source "$SCRIPT_DIR/lib/multiarch-images.sh"

VERSION=${VERSION:-v6.9.6-release}
OUTPUT_DIR=${OUTPUT_DIR:-.}
IMAGE_DOMAIN=${IMAGE_DOMAIN:-registry.cn-hangzhou.aliyuncs.com}
IMAGE_NAMESPACE=${IMAGE_NAMESPACE:-goodrain}
SHORT_VERSION=${VERSION#v}
SHORT_VERSION=${SHORT_VERSION%-release}

image_list=(
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rainbond:$VERSION"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rbd-chaos:$VERSION"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rbd-mq:$VERSION"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rainbond-operator:$VERSION"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rbd-worker:$VERSION"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rbd-api:$VERSION"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rbd-init-probe:$VERSION"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rbd-monitor:v2.20.0"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/apisix-ingress-controller:v1.8.3"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/apisix:3.9.1-debian-fix"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/local-path-provisioner:v0.0.30"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/minio:RELEASE.2023-10-24T04-42-36Z"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/rbd-db:8.0.19"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/registry:2.6.2"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/alpine:3"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/mysql:8.0.40-debian-12-r5"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/nfs-subdir-external-provisioner:v4.0.2"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/toolbox:v1.0"
)

output="$OUTPUT_DIR/rainbond-images-${SHORT_VERSION}-multiarch.tar.zst"
multiarch_package_images "$output" "${image_list[@]}"
multiarch_upload_if_enabled "$output" "tos://rainbond-pkg/roi/rainbond-images-${SHORT_VERSION}-multiarch.tar.zst"
