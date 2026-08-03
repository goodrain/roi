#!/usr/bin/env bash

set -euo pipefail

CTR_BIN=${CTR_BIN:-ctr}
ZSTD_BIN=${ZSTD_BIN:-zstd}
MULTIARCH_NAMESPACE=${MULTIARCH_NAMESPACE:-roi-multiarch-$$}
MULTIARCH_NAMESPACE_READY=false

multiarch_ctr_root() {
  if [ -n "${CONTAINERD_ADDRESS:-}" ]; then
    "$CTR_BIN" --address "$CONTAINERD_ADDRESS" "$@"
    return
  fi
  "$CTR_BIN" "$@"
}

multiarch_ctr() {
  multiarch_ctr_root -n "$MULTIARCH_NAMESPACE" "$@"
}

multiarch_cleanup() {
  if [ "$MULTIARCH_NAMESPACE_READY" = true ]; then
    multiarch_ctr_root namespaces remove "$MULTIARCH_NAMESPACE" >/dev/null 2>&1 || true
    MULTIARCH_NAMESPACE_READY=false
  fi
}

multiarch_init() {
  multiarch_ctr_root namespaces create "$MULTIARCH_NAMESPACE" >/dev/null 2>&1 || true
  MULTIARCH_NAMESPACE_READY=true
  trap multiarch_cleanup EXIT
}

multiarch_pull_and_verify() {
  local image
  for image in "$@"; do
    multiarch_ctr images pull --all-platforms "$image"
    # containerd 1.7 check validates only the native platform; the final
    # export --all-platforms call below enforces completeness for every index.
    multiarch_ctr images check "name==$image"
  done
}

multiarch_export() {
  local output=$1
  shift
  if [ "$#" -eq 0 ]; then
    echo "no image references supplied for multiarch export" >&2
    return 1
  fi

  mkdir -p "$(dirname "$output")"
  multiarch_ctr images export --all-platforms - "$@" | "$ZSTD_BIN" -T0 -19 -o "$output"
}

multiarch_package_images() {
  local output=$1
  shift
  multiarch_init
  multiarch_pull_and_verify "$@"
  multiarch_export "$output" "$@"
}

multiarch_upload_if_enabled() {
  local source=$1
  local destination=$2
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
