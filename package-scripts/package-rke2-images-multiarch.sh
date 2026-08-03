#!/usr/bin/env bash

set -euo pipefail

# Usage: VERSION=v1.30.4+rke2r1 ./package-rke2-images-multiarch.sh
# Set RKE2_AMD64_IMAGE_LIST and RKE2_ARM64_IMAGE_LIST to use local list files.

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=lib/multiarch-images.sh
source "$SCRIPT_DIR/lib/multiarch-images.sh"

VERSION=${VERSION:-v1.30.4+rke2r1}
OUTPUT_DIR=${OUTPUT_DIR:-.}
CURL_BIN=${CURL_BIN:-curl}
RKE2_AMD64_IMAGE_LIST=${RKE2_AMD64_IMAGE_LIST:-}
RKE2_ARM64_IMAGE_LIST=${RKE2_ARM64_IMAGE_LIST:-}
temporary_dir=$(mktemp -d)

cleanup() {
  multiarch_cleanup
  rm -f "$temporary_dir/rke2-images.linux-amd64.txt" "$temporary_dir/rke2-images.linux-arm64.txt"
  rmdir "$temporary_dir" 2>/dev/null || true
}
trap cleanup EXIT

encoded_version=${VERSION//+/%2B}
release_url="https://github.com/rancher/rke2/releases/download/${encoded_version}"

if [ -z "$RKE2_AMD64_IMAGE_LIST" ]; then
  RKE2_AMD64_IMAGE_LIST="$temporary_dir/rke2-images.linux-amd64.txt"
  "$CURL_BIN" -fL "$release_url/rke2-images.linux-amd64.txt" -o "$RKE2_AMD64_IMAGE_LIST"
fi
if [ -z "$RKE2_ARM64_IMAGE_LIST" ]; then
  RKE2_ARM64_IMAGE_LIST="$temporary_dir/rke2-images.linux-arm64.txt"
  "$CURL_BIN" -fL "$release_url/rke2-images.linux-arm64.txt" -o "$RKE2_ARM64_IMAGE_LIST"
fi

for image_list_file in "$RKE2_AMD64_IMAGE_LIST" "$RKE2_ARM64_IMAGE_LIST"; do
  if [ ! -f "$image_list_file" ]; then
    echo "RKE2 image list not found: $image_list_file" >&2
    exit 1
  fi
done

image_list=()
while IFS= read -r image; do
  if [ -n "$image" ] && [[ "$image" != \#* ]]; then
    image_list+=("$image")
  fi
done < <(sed 's/\r$//' "$RKE2_AMD64_IMAGE_LIST" "$RKE2_ARM64_IMAGE_LIST" | LC_ALL=C sort -u)

if [ "${#image_list[@]}" -eq 0 ]; then
  echo "no image references found in RKE2 image lists" >&2
  exit 1
fi

output="$OUTPUT_DIR/rke2-images-multiarch.tar.zst"
multiarch_init
trap cleanup EXIT
multiarch_pull_and_verify "${image_list[@]}"
multiarch_export "$output" "${image_list[@]}"
multiarch_upload_if_enabled "$output" "tos://rainbond-pkg/rke2/releases/download/${VERSION}/rke2-images-multiarch.tar.zst"
