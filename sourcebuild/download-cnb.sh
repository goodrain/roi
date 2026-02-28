#!/bin/bash
# Rainbond CNB (Cloud Native Buildpack) 离线包下载打包脚本
# 下载 CNB 相关的 Node.js 和 Nginx 包，按架构打包为 zst 格式

set -e

BASE_URL="${BASE_URL:-https://buildpack.rainbond.com}"
ARCH="${ARCH:-arm64}"
OUTPUT_DIR="${OUTPUT_DIR:-cnb-packages}"

# 标准化架构名称
case "$ARCH" in
    amd64|x86_64)
        ARCH="amd64"
        NODE_ARCH="linux-x64"
        ;;
    arm64|aarch64)
        ARCH="arm64"
        NODE_ARCH="linux-arm64"
        ;;
    *)
        echo "Unsupported architecture: $ARCH"
        exit 1
        ;;
esac

echo "========================================"
echo "Rainbond CNB Offline Downloader"
echo "========================================"
echo "Architecture: $ARCH"
echo "Output Directory: $OUTPUT_DIR"
echo "========================================"

download() {
    local url="$1"
    local output="$2"
    local dir
    dir=$(dirname "$output")

    mkdir -p "$dir"

    if [ -f "$output" ]; then
        echo "[SKIP] $output"
        return 0
    fi

    echo "[DOWN] $url"
    if curl -fsSL --retry 3 --retry-delay 2 -o "$output" "$url"; then
        return 0
    else
        echo "[WARN] Failed: $url"
        rm -f "$output"
        return 1
    fi
}

mkdir -p "$OUTPUT_DIR"

# === CNB Node.js ===
echo ""
echo "=== Downloading CNB Node.js packages ==="
CNB_NODE_VERSIONS=("v18.20.7" "v18.20.8" "v20.19.6" "v20.20.0" "v22.21.1" "v22.22.0" "v24.12.0" "v24.13.0")
for v in "${CNB_NODE_VERSIONS[@]}"; do
    download "$BASE_URL/cnb/dist/$v/node-$v-$NODE_ARCH.tar.xz" \
        "$OUTPUT_DIR/cnb/dist/$v/node-$v-$NODE_ARCH.tar.xz"
done

# === CNB Nginx ===
echo ""
echo "=== Downloading CNB Nginx packages ==="
if [ "$ARCH" = "amd64" ]; then
    download "$BASE_URL/cnb/nginx/nginx_1.29.4_linux_amd64_noble_c71a83a0.tgz" \
        "$OUTPUT_DIR/cnb/nginx/nginx_1.29.4_linux_amd64_noble_c71a83a0.tgz"
else
    download "$BASE_URL/cnb/nginx/nginx_1.29.4_linux_arm64_noble_6ed4479a.tgz" \
        "$OUTPUT_DIR/cnb/nginx/nginx_1.29.4_linux_arm64_noble_6ed4479a.tgz"
fi

# === 打包为 zst 格式 ===
echo ""
echo "=== Packaging to zst ==="
PACKAGE_NAME="cnb-packages-${ARCH}.tar.zst"

tar -cf - -C "$OUTPUT_DIR/cnb" . | zstd -T0 -19 -o "$PACKAGE_NAME"

echo ""
echo "========================================"
echo "Done!"
echo "Architecture: $ARCH"
echo "Package: $PACKAGE_NAME"
echo "Package size: $(du -sh "$PACKAGE_NAME" | cut -f1)"
echo "========================================"
