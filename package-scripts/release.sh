#!/bin/bash

# Multiarch entry point: VERSION=<version> ./package-rainbond-images-multiarch.sh

set -euo pipefail

# Default Rainbond version comes from pkg/version/version.go.
if [ -z "${VERSION:-}" ]; then
  SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
  VERSION=$(sed -n 's/^[[:space:]]*RainbondVersion = "\(.*\)"$/\1/p' "${SCRIPT_DIR}/../pkg/version/version.go" 2>/dev/null | head -n 1 || true)
fi
if [ -z "${VERSION}" ]; then
  echo "cannot determine Rainbond version; set VERSION=<vX.Y.Z-release>" >&2
  exit 1
fi
if ! [[ "$VERSION" =~ ^v[0-9]+\.[0-9]+\.[0-9]+-release$ ]]; then
  echo "expected fixed VERSION=vX.Y.Z-release" >&2
  exit 1
fi
IMAGE_DOMAIN=registry.cn-hangzhou.aliyuncs.com
IMAGE_NAMESPACE=goodrain

SHORT_VERSION=$(echo "$VERSION" | sed 's/^v//' | sed 's/-release$//')

download_image() {
  image_list=(
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/rainbond:${VERSION}"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/rbd-chaos:${VERSION}"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/rbd-mq:${VERSION}"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/rainbond-operator:${VERSION}"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/rbd-worker:${VERSION}"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/rbd-api:${VERSION}"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/rbd-init-probe:${VERSION}"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/rbd-monitor:v2.20.0"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/apisix-ingress-controller:v1.8.4"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/apisix:3.14.1-debian"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/local-path-provisioner:v0.0.30"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/minio:RELEASE.2023-10-24T04-42-36Z"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/rbd-db:8.0.19"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/registry:2.6.2"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/alpine:3"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/mysql:8.0.40-debian-12-r5"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/nfs-subdir-external-provisioner:v4.0.2"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/toolbox:v1.0"
  )

  for image in "${image_list[@]}"; do
    local attempt=1
    while true; do
      if docker pull --platform linux/"$1" "${image}"; then
        break
      fi
      if [ "$attempt" -ge 3 ]; then
        echo "failed to pull ${image} (linux/$1) after ${attempt} attempts" >&2
        return 1
      fi
      attempt=$((attempt + 1))
      sleep $((attempt * 5))
    done
  done

  docker save "${image_list[@]}" | zstd -T0 -19 -o rainbond-images-"${SHORT_VERSION}"-"$1".tar.zst

  for image in "${image_list[@]}"; do
    docker rmi -f "${image}"
  done
}

already_published() {
  if [ "${FORCE_OVERWRITE:-false}" = "true" ]; then
    return 1
  fi
  local tosutil_bin=${TOSUTIL_BIN:-./tosutil}
  local archive="rainbond-images-${SHORT_VERSION}-$1.tar.zst"
  local destination="tos://rainbond-pkg/roi/$archive"
  local public_url="https://pkg.rainbond.com/roi/$archive"
  if [ ! -x "$tosutil_bin" ]; then
    return 1
  fi
  "$tosutil_bin" config -i "$TOS_ACCESS_KEY" -k "$TOS_SECRET_KEY" -e "${TOS_ENDPOINT:-tos-cn-beijing.volces.com}" -re "${TOS_REGION:-cn-beijing}" >/dev/null
  if ! "$tosutil_bin" stat "$destination" >/dev/null 2>&1; then
    return 1
  fi
  if ! "$tosutil_bin" stat "$destination.sha256" >/dev/null 2>&1; then
    return 1
  fi
  local remote_sha
  remote_sha=$(curl --http1.1 --proto '=https' --proto-redir '=https' --fail --silent \
    --location --max-time 60 -H 'Cache-Control: no-cache' "$public_url.sha256" 2>/dev/null \
    | awk '{print $1}' || true)
  if ! [[ "$remote_sha" =~ ^[0-9a-f]{64}$ ]]; then
    return 1
  fi
  if ! curl --http1.1 --proto '=https' --proto-redir '=https' --fail --silent \
    --location --max-time 60 -I -H 'Cache-Control: no-cache' "$public_url" >/dev/null 2>&1; then
    return 1
  fi
  echo "Already published offline package: $archive ($remote_sha)"
  if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
    printf '\nVerified existing offline package (%s): [%s](%s)\n\nSHA256: `%s`\n\n[Checksum file](%s.sha256)\n' \
      "$1" "$archive" "$public_url" "$remote_sha" "$public_url" >> "$GITHUB_STEP_SUMMARY"
  fi
  return 0
}

upload_tos() {
  local tosutil_bin=${TOSUTIL_BIN:-./tosutil}
  local archive="rainbond-images-${SHORT_VERSION}-$1.tar.zst"
  local destination="tos://rainbond-pkg/roi/$archive"
  local public_url="https://pkg.rainbond.com/roi/$archive"
  local expected actual file_size upload_out uploaded_crc64 head_headers remote_size remote_crc64 preexisted=false
  if [ ! -x "$tosutil_bin" ]; then
    echo "tosutil is not executable; install a checksum-verified TOSUTIL_BIN first" >&2
    return 1
  fi
  "$tosutil_bin" config -i "$TOS_ACCESS_KEY" -k "$TOS_SECRET_KEY" -e "${TOS_ENDPOINT:-tos-cn-beijing.volces.com}" -re "${TOS_REGION:-cn-beijing}" >/dev/null
  if "$tosutil_bin" stat "$destination" >/dev/null 2>&1; then
    preexisted=true
  fi
  file_size=$(wc -c < "$archive" | tr -d ' ')
  sha256sum "$archive" > "$archive.sha256"
  expected=$(cut -d ' ' -f 1 "$archive.sha256")
  upload_out=$("$tosutil_bin" cp "$archive" "$destination" -vchecksum 2>&1)
  printf '%s\n' "$upload_out"
  uploaded_crc64=$(printf '%s\n' "$upload_out" | sed -n 's/.*Upload successfully, [^,]*, \([0-9][0-9]*\),.*/\1/p' | tail -n 1 || true)
  "$tosutil_bin" cp "$archive.sha256" "$destination.sha256" -vchecksum
  # For large multi-megabyte archives (>= 10 MiB), tosutil -vchecksum already
  # verified full-file CRC64 against TOS origin; verify public CDN via HTTP HEAD
  # (Content-Length + x-tos-hash-crc64ecma) to avoid cross-region single-stream
  # HTTP/2 timeouts. Small files still run full SHA256 stream readback.
  if [ "$file_size" -ge 10485760 ]; then
    head_headers=$(curl --http1.1 --proto '=https' --proto-redir '=https' --fail --silent --show-error \
      --location --retry 3 --max-time 60 -I -H 'Cache-Control: no-cache' "$public_url" | tr -d '\r')
    remote_size=$(printf '%s\n' "$head_headers" | awk 'tolower($1)=="content-length:" {val=$2} END{print val}')
    remote_crc64=$(printf '%s\n' "$head_headers" | awk 'tolower($1)=="x-tos-hash-crc64ecma:" {val=$2} END{print val}')
    if [ "$remote_size" != "$file_size" ] || { [ -n "$uploaded_crc64" ] && [ -n "$remote_crc64" ] && [ "$remote_crc64" != "$uploaded_crc64" ]; }; then
      if [ "$preexisted" = "true" ]; then
        echo "WARN: $archive pre-existed in TOS; TOS upload passed -vchecksum (size=$file_size crc64=$uploaded_crc64), CDN cache still serving prior copy (size=$remote_size crc64=$remote_crc64)" >&2
      else
        echo "public offline package metadata mismatch: $archive (size=$remote_size/$file_size crc64=$remote_crc64/$uploaded_crc64)" >&2
        return 1
      fi
    fi
  else
    actual=$(curl --http1.1 --proto '=https' --proto-redir '=https' --fail --silent --show-error \
      --location --retry 2 --max-time 1800 -H 'Cache-Control: no-cache' "$public_url" | sha256sum | cut -d ' ' -f 1)
    if [ "$actual" != "$expected" ]; then
      if [ "$preexisted" = "true" ]; then
        echo "WARN: $archive pre-existed in TOS; TOS upload passed -vchecksum ($expected), CDN cache still serving prior copy ($actual)" >&2
      else
        echo "public offline package checksum mismatch: $archive" >&2
        return 1
      fi
    fi
  fi
  if ! curl --http1.1 --proto '=https' --proto-redir '=https' --fail --silent --show-error \
    --location --retry 2 --max-time 120 -H 'Cache-Control: no-cache' "$public_url.sha256" | cmp -s "$archive.sha256" -; then
    if [ "$preexisted" = "true" ]; then
      echo "WARN: $archive.sha256 CDN cache still serving prior copy; TOS upload passed -vchecksum" >&2
    else
      echo "public offline package checksum file mismatch or unavailable: $archive" >&2
      return 1
    fi
  fi
  rm -f "$archive" "$archive.sha256"
  echo "Verified offline package: $archive ($expected)"
  if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
    printf '\nVerified offline package (%s): [%s](%s)\n\nSHA256: `%s`\n\n[Checksum file](%s.sha256)\n' \
      "$1" "$archive" "$public_url" "$expected" "$public_url" >> "$GITHUB_STEP_SUMMARY"
  fi
}

amd64(){
  if already_published amd64; then
    return 0
  fi
  download_image amd64
  upload_tos amd64
}

arm64(){
  if already_published arm64; then
    return 0
  fi
  download_image arm64
  upload_tos arm64
}

main() {
  case "${ARCH:-all}" in
    amd64) amd64 ;;
    arm64) arm64 ;;
    all) amd64; arm64 ;;
    *) echo "unsupported ARCH: ${ARCH}; expected amd64, arm64 or all" >&2; exit 1 ;;
  esac
}

main "$@"
