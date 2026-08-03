#!/usr/bin/env bash

set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=lib/multiarch-images.sh
source "$SCRIPT_DIR/lib/multiarch-images.sh"

OUTPUT_DIR=${OUTPUT_DIR:-.}
IMAGE_DOMAIN=${IMAGE_DOMAIN:-registry.cn-hangzhou.aliyuncs.com}
IMAGE_NAMESPACE=${IMAGE_NAMESPACE:-goodrain}

image_list=(
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/buildkit:v0.12.0"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/ubuntu-noble-builder:0.0.98"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/ubuntu-noble-run:0.0.73"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/builder-jammy-full:0.3.613"
  "$IMAGE_DOMAIN/$IMAGE_NAMESPACE/run-jammy-full:0.1.141"
)

output="$OUTPUT_DIR/cnb-images-multiarch.tar.zst"
multiarch_package_images "$output" "${image_list[@]}"
multiarch_upload_if_enabled "$output" "tos://rainbond-pkg/roi/cnb-images-multiarch.tar.zst"
