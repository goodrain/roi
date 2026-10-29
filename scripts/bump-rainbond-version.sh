#!/usr/bin/env bash
# Bump the default Rainbond version shipped with ROI.
#
# Usage: scripts/bump-rainbond-version.sh <vX.Y.Z-release> [--skip-check]
#
# Updates the single source (pkg/version/version.go) and the cluster.yaml
# example, then runs `make check` unless --skip-check is given.

set -euo pipefail

usage() {
  echo "Usage: $0 <vX.Y.Z-release> [--skip-check]" >&2
  exit 2
}

[ $# -ge 1 ] || usage
TAG=$1
SKIP_CHECK=false
if [ $# -ge 2 ]; then
  [ "$2" = "--skip-check" ] || usage
  SKIP_CHECK=true
fi

if ! [[ "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+-release$ ]]; then
  echo "invalid version '$TAG': expected format vX.Y.Z-release (e.g. v6.9.11-release)" >&2
  exit 2
fi

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT"

VERSION_GO=pkg/version/version.go
CLUSTER_YAML=cluster.yaml

# Portable in-place replace (BSD and GNU sed differ on -i).
replace_once() {
  local file=$1 pattern=$2 replacement=$3 tmp
  grep -Eq "$pattern" "$file" || { echo "pattern not found in $file: $pattern" >&2; exit 1; }
  tmp=$(mktemp)
  sed -E "s|$pattern|$replacement|" "$file" > "$tmp"
  cat "$tmp" > "$file"
  rm -f "$tmp"
}

replace_once "$VERSION_GO" '^([[:space:]]*RainbondVersion = ")[^"]*(")$' "\\1${TAG}\\2"
replace_once "$CLUSTER_YAML" '^([[:space:]]*version: )v[0-9]+\.[0-9]+\.[0-9]+-release$' "\\1${TAG}"

echo "Rainbond version set to ${TAG}:"
grep -n 'RainbondVersion = ' "$VERSION_GO"
grep -n "version: ${TAG}" "$CLUSTER_YAML"

if [ "$SKIP_CHECK" = true ]; then
  echo "Skipping make check (--skip-check)"
else
  make check
fi
