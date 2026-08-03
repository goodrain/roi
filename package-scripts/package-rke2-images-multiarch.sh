#!/usr/bin/env bash

set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=lib/multiarch-images.sh
source "$SCRIPT_DIR/lib/multiarch-images.sh"

VERSION=${VERSION:?VERSION is required, for example v1.31.6+rke2r1}
OUTPUT_DIR=${OUTPUT_DIR:-.}
RKE2_AMD64_ARCHIVE=${RKE2_AMD64_ARCHIVE:-rke2-images.linux-amd64.tar.zst}
archive=$RKE2_AMD64_ARCHIVE
temporary_archive=

cleanup() {
  multiarch_cleanup
  if [ -n "$temporary_archive" ]; then
    rm -f "$temporary_archive"
  fi
}
trap cleanup EXIT

if [ ! -f "$archive" ]; then
  temporary_archive=$(mktemp)
  archive=$temporary_archive
  encoded_version=${VERSION//+/%2B}
  curl -fL "https://pkg.rainbond.com/rke2/releases/download/${encoded_version}/rke2-images.linux-amd64.tar.zst" -o "$archive"
fi

multiarch_init
trap cleanup EXIT
"$ZSTD_BIN" -d -c "$archive" | multiarch_ctr images import --no-unpack -

image_list=()
while IFS= read -r image; do
  if [ -n "$image" ] && [[ "$image" != sha256:* ]]; then
    image_list+=("$image")
  fi
done < <(multiarch_ctr images list -q)

if [ "${#image_list[@]}" -eq 0 ]; then
  echo "no image references found in $archive" >&2
  exit 1
fi

output="$OUTPUT_DIR/rke2-images-multiarch.tar.zst"
multiarch_pull_and_verify "${image_list[@]}"
multiarch_export "$output" "${image_list[@]}"
multiarch_upload_if_enabled "$output" "tos://rainbond-pkg/rke2/releases/download/${VERSION}/rke2-images-multiarch.tar.zst"
