#!/usr/bin/env bash
# Consume the immutable CNB packages published with this exact Rainbond release.
set -euo pipefail
script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
: "${VERSION:?set VERSION=vX.Y.Z-release to select an immutable CNB release}"
args=(--release "$VERSION" --output-dir "${OUTPUT_DIR:-offline-packages}" --architecture "${ARCH:-all}")
if [ -n "${CNB_MANIFEST_FILE:-}" ]; then
  : "${CNB_MANIFEST_SHA256:?CNB_MANIFEST_SHA256 is required with CNB_MANIFEST_FILE}"
  args+=(--manifest-file "$CNB_MANIFEST_FILE")
fi
if [ -n "${CNB_EXPECTED_BUILDER:-}${CNB_EXPECTED_RUN:-}" ]; then
  : "${CNB_MANIFEST_SHA256:?platform binding requires CNB_MANIFEST_SHA256}"
  : "${CNB_EXPECTED_BUILDER:?platform binding requires CNB_EXPECTED_BUILDER}"
  : "${CNB_EXPECTED_RUN:?platform binding requires CNB_EXPECTED_RUN}"
  args+=(--expected-builder "$CNB_EXPECTED_BUILDER" --expected-run "$CNB_EXPECTED_RUN")
fi
if [ -n "${CNB_MANIFEST_SHA256:-}" ]; then
  args+=(--manifest-sha256 "$CNB_MANIFEST_SHA256")
fi
exec python3 "$script_dir/../scripts/download-cnb-release.py" "${args[@]}"
