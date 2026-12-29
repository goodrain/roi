#!/bin/bash

# Pack and publish versioned CNB offline packages for a fixed Rainbond release
# to tos://rainbond-pkg/roi/ (https://pkg.rainbond.com/roi/).
#
# Never overwrites legacy unversioned cnb-images-*.tar.zst or
# cnb-packages-*.tar.zst archives used by Rainbond <= 6.12.x.

set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO_ROOT=$(cd "${SCRIPT_DIR}/.." && pwd)

if [ -z "${VERSION:-}" ]; then
  VERSION=$(sed -n 's/^[[:space:]]*RainbondVersion = "\(.*\)"$/\1/p' "${REPO_ROOT}/pkg/version/version.go" 2>/dev/null | head -n 1 || true)
fi
if ! [[ "${VERSION:-}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+-release$ ]]; then
  echo "expected fixed VERSION=vX.Y.Z-release" >&2
  exit 1
fi

ARCH="${ARCH:-amd64}"
if [ "$ARCH" != "amd64" ] && [ "$ARCH" != "arm64" ]; then
  echo "unsupported ARCH: ${ARCH}; expected amd64 or arm64" >&2
  exit 1
fi

if [ -z "${INCLUDE_CNB_IMAGES:-}" ]; then
  if [ "$ARCH" = "amd64" ]; then
    INCLUDE_CNB_IMAGES=true
  else
    INCLUDE_CNB_IMAGES=false
  fi
fi

SHORT_VERSION=$(echo "$VERSION" | sed 's/^v//' | sed 's/-release$//')
TOSUTIL_BIN="${TOSUTIL_BIN:-./tosutil}"
CNB_OUTPUT_DIR="${CNB_OUTPUT_DIR:-${REPO_ROOT}/.cnb-offline-work-${ARCH}}"
TOS_BASE="${CNB_TOS_BASE:-tos://rainbond-pkg/roi}"
PUBLIC_BASE="${CNB_PUBLIC_BASE:-https://pkg.rainbond.com/roi}"

if [ ! -x "$TOSUTIL_BIN" ]; then
  echo "tosutil is not executable; install a checksum-verified TOSUTIL_BIN first" >&2
  exit 1
fi

"$TOSUTIL_BIN" config -i "$TOS_ACCESS_KEY" -k "$TOS_SECRET_KEY" \
  -e "${TOS_ENDPOINT:-tos-cn-beijing.volces.com}" \
  -re "${TOS_REGION:-cn-beijing}" >/dev/null

upload_verified_file() {
  local local_file="$1"
  local remote_name="$2"
  local destination="${TOS_BASE}/${remote_name}"
  local public_url="${PUBLIC_BASE}/${remote_name}"
  local sidecar="${local_file}.upload.sha256"
  local expected remote_sha actual preexisted=false

  if [ ! -f "$local_file" ]; then
    echo "missing local CNB artifact: $local_file" >&2
    return 1
  fi

  expected=$(sha256sum "$local_file" | cut -d ' ' -f 1)
  printf '%s  %s\n' "$expected" "$remote_name" > "$sidecar"

  if "$TOSUTIL_BIN" stat "$destination" >/dev/null 2>&1; then
    preexisted=true
    remote_sha=$(curl --proto '=https' --proto-redir '=https' --fail --silent \
      --location --max-time 60 -H 'Cache-Control: no-cache' "${public_url}.sha256" 2>/dev/null \
      | awk '{print $1}' || true)
    if [ "$remote_sha" = "$expected" ]; then
      echo "Already published with matching SHA256: $remote_name ($expected)"
      rm -f "$local_file" "$sidecar"
      if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
        printf '\nVerified CNB package: [%s](%s)\n\nSHA256: `%s`\n\n[Checksum file](%s.sha256)\n' \
          "$remote_name" "$public_url" "$expected" "$public_url" >> "$GITHUB_STEP_SUMMARY"
      fi
      return 0
    fi
  fi

  "$TOSUTIL_BIN" cp "$local_file" "$destination" -vchecksum
  "$TOSUTIL_BIN" cp "$sidecar" "${destination}.sha256" -vchecksum

  actual=$(curl --proto '=https' --proto-redir '=https' --fail --silent --show-error \
    --location --retry 2 --max-time 1800 -H 'Cache-Control: no-cache' "$public_url" \
    | sha256sum | cut -d ' ' -f 1)
  if [ "$actual" != "$expected" ]; then
    if [ "$preexisted" = "true" ]; then
      echo "WARN: $remote_name pre-existed in TOS; TOS upload passed -vchecksum ($expected), CDN cache still serving prior copy ($actual)" >&2
    else
      echo "public CNB package checksum mismatch: $remote_name (got $actual, expected $expected)" >&2
      return 1
    fi
  fi

  if ! curl --proto '=https' --proto-redir '=https' --fail --silent --show-error \
    --location --retry 2 --max-time 120 -H 'Cache-Control: no-cache' "${public_url}.sha256" \
    | cmp -s "$sidecar" -; then
    if [ "$preexisted" = "true" ]; then
      echo "WARN: ${remote_name}.sha256 CDN cache still serving prior copy; TOS upload passed -vchecksum" >&2
    else
      echo "public CNB checksum file mismatch or unavailable: ${remote_name}.sha256" >&2
      return 1
    fi
  fi

  rm -f "$local_file" "$sidecar"
  echo "Verified CNB package: $remote_name ($expected)"
  if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
    printf '\nVerified CNB package: [%s](%s)\n\nSHA256: `%s`\n\n[Checksum file](%s.sha256)\n' \
      "$remote_name" "$public_url" "$expected" "$public_url" >> "$GITHUB_STEP_SUMMARY"
  fi
}

cleanup() {
  rm -rf "$CNB_OUTPUT_DIR"
}
trap cleanup EXIT

rm -rf "$CNB_OUTPUT_DIR"
mkdir -p "$CNB_OUTPUT_DIR"

args=(--release "$VERSION" --architecture "$ARCH" --output-dir "$CNB_OUTPUT_DIR")
if [ "$INCLUDE_CNB_IMAGES" != "true" ]; then
  args+=(--skip-images)
fi
if [ -n "${CNB_MANIFEST_SHA256:-}${CNB_EXPECTED_BUILDER:-}${CNB_EXPECTED_RUN:-}" ]; then
  : "${CNB_MANIFEST_SHA256:?supply the complete publisher CNB binding}"
  : "${CNB_EXPECTED_BUILDER:?supply the complete publisher CNB binding}"
  : "${CNB_EXPECTED_RUN:?supply the complete publisher CNB binding}"
  args+=(
    --manifest-sha256 "$CNB_MANIFEST_SHA256"
    --expected-builder "$CNB_EXPECTED_BUILDER"
    --expected-run "$CNB_EXPECTED_RUN"
  )
fi

echo "Packing CNB offline release ${VERSION} (arch=${ARCH}, include_images=${INCLUDE_CNB_IMAGES})..."
python3 "${REPO_ROOT}/scripts/download-cnb-release.py" "${args[@]}"

dep_archive="${CNB_OUTPUT_DIR}/cnb-packages-${ARCH}.tar.gz"
if [ ! -f "$dep_archive" ]; then
  dep_name=$(python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); m=[p["name"] for p in d.get("packages",[]) if p.get("kind")=="dependencies" and p.get("architecture")==sys.argv[2]]; print(m[0] if m else "")' "${CNB_OUTPUT_DIR}/cnb-release.json" "$ARCH")
  if [ -n "$dep_name" ]; then
    dep_archive="${CNB_OUTPUT_DIR}/${dep_name}"
  fi
fi
upload_verified_file "$dep_archive" "cnb-packages-${SHORT_VERSION}-${ARCH}.tar.gz"

if [ "$INCLUDE_CNB_IMAGES" = "true" ]; then
  img_archive="${CNB_OUTPUT_DIR}/cnb-images-all.tar.gz"
  if [ ! -f "$img_archive" ]; then
    img_name=$(python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); m=[p["name"] for p in d.get("packages",[]) if p.get("kind")=="images" and p.get("architecture")=="all"]; print(m[0] if m else "")' "${CNB_OUTPUT_DIR}/cnb-release.json")
    if [ -n "$img_name" ]; then
      img_archive="${CNB_OUTPUT_DIR}/${img_name}"
    fi
  fi
  upload_verified_file "$img_archive" "cnb-images-${SHORT_VERSION}-all.tar.gz"
  upload_verified_file "${CNB_OUTPUT_DIR}/cnb-release.json" "cnb-release-${SHORT_VERSION}.json"
fi
