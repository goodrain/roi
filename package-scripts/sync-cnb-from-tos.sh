#!/bin/bash

set -euo pipefail

if [ ! -f tosutil ]; then
  wget -q https://m645b3e1bb36e-mrap.mrap.accesspoint.tos-global.volces.com/linux/amd64/tosutil  -O tosutil
  chmod +x tosutil
fi

# Configure TOS CLI with the provided credentials and endpoint
./tosutil config -i "$TOS_ACCESS_KEY" -k "$TOS_SECRET_KEY" -e tos-cn-beijing.volces.com -re cn-beijing

# 1. Download the whole CNB prefix from TOS to ./cnb/...
./tosutil cp "tos://buildpack/cnb" "./" -r -f

[ -d ./cnb ] || {
  echo "cnb directory not found after sync" >&2
  exit 1
}

package_arch() {
  local arch="$1"
  shift
  local package="cnb-packages-${arch}.tar.zst"
  local exclude_args=()
  local pattern

  for pattern in "$@"; do
    exclude_args+=("--exclude=${pattern}")
  done

  tar "${exclude_args[@]}" -cf - -C ./cnb . | zstd -T0 -19 -o "$package"
}

upload_package() {
  local package="$1"
  ./tosutil cp "$package" "tos://rainbond-pkg/roi/$package"
}

# 2. Package both architectures from the same synced tree.
package_arch amd64 '*arm64*' '*aarch64*'
package_arch arm64 '*amd64*' '*x86_64*' '*linux-x64*'

# 3. Upload the packed files back to TOS.
upload_package cnb-packages-amd64.tar.zst
upload_package cnb-packages-arm64.tar.zst
