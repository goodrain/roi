#!/usr/bin/env bash
# Compatibility entry point. Never recursively sync the mutable TOS CNB prefix.
set -euo pipefail
script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
exec bash "$script_dir/prepare-cnb-release.sh" "$@"
