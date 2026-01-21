#!/bin/bash
# Rainbond Buildpack 离线包下载脚本
# 根据架构自动下载对应的构建包

set -e

# 基础配置
BASE_URL="${BASE_URL:-https://buildpack.rainbond.com}"
OUTPUT_DIR="${OUTPUT_DIR:-/buildpack}"
ARCH="${TARGETARCH:-$(uname -m)}"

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
echo "Rainbond Buildpack Offline Downloader"
echo "========================================"
echo "Base URL: $BASE_URL"
echo "Output Directory: $OUTPUT_DIR"
echo "Architecture: $ARCH"
echo "========================================"

# 下载函数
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

# 创建目录
mkdir -p "$OUTPUT_DIR"

echo ""
echo "=== Downloading JDK packages ==="
# JDK jammy-22 版本
JDK_VERSIONS=(
    "openjdk-25.0.0.tar.gz"
    "openjdk-21.0.2.tar.gz"
    "openjdk16.0.2_7.tar.gz"
    "openjdk15.0.2_7.tar.gz"
    "openjdk14.0.2_12.tar.gz"
    "openjdk13.0.2_8.tar.gz"
    "openjdk12.0.2_10.tar.gz"
    "openjdk11.0.19_7.tar.gz"
    "openjdk10.0.2_13.tar.gz"
    "openjdk9_181.tar.gz"
    "openjdk8_362_09.tar.gz"
)

if [ "$ARCH" = "amd64" ]; then
    JDK_VERSIONS+=("openjdk_17.0.9.tar.gz")
    for v in "${JDK_VERSIONS[@]}"; do
        download "$BASE_URL/jdk/jammy-22/$v" "$OUTPUT_DIR/jdk/jammy-22/$v"
    done
    # Oracle JDK
    download "$BASE_URL/jdk/jdk-11.0.1_linux-x64_bin.tar.gz" "$OUTPUT_DIR/jdk/jdk-11.0.1_linux-x64_bin.tar.gz"
    # Legacy JDK
    download "$BASE_URL/jdk/openjdk1.8.0_20.tar.gz" "$OUTPUT_DIR/jdk/openjdk1.8.0_20.tar.gz"
    download "$BASE_URL/jdk/openjdk1.7.0_55.tar.gz" "$OUTPUT_DIR/jdk/openjdk1.7.0_55.tar.gz"
    download "$BASE_URL/jdk/openjdk1.6.0_27.tar.gz" "$OUTPUT_DIR/jdk/openjdk1.6.0_27.tar.gz"
    # JRE
    download "$BASE_URL/jdk/cedar-14/OpenJDK11U-jre_x86_64_linux.tar.gz" "$OUTPUT_DIR/jdk/cedar-14/OpenJDK11U-jre_x86_64_linux.tar.gz"
else
    JDK_VERSIONS+=("openjdk_17.tar.gz")
    for v in "${JDK_VERSIONS[@]}"; do
        download "$BASE_URL/jdk/jammy-22/arm64/$v" "$OUTPUT_DIR/jdk/jammy-22/arm64/$v"
    done
    # Oracle JDK
    download "$BASE_URL/jdk/jdk-11.0.13_linux-aarch64_bin.tar.gz" "$OUTPUT_DIR/jdk/jdk-11.0.13_linux-aarch64_bin.tar.gz"
    # JRE
    download "$BASE_URL/jdk/cedar-14/arm64/OpenJDK11U-jre_aarch64_linux.tar.gz" "$OUTPUT_DIR/jdk/cedar-14/arm64/OpenJDK11U-jre_aarch64_linux.tar.gz"
fi

echo ""
echo "=== Downloading Maven packages ==="
MAVEN_VERSIONS=("3.1.1" "3.2.5" "3.3.9" "3.5.4" "3.6.3" "3.8.8" "3.9.1")
for v in "${MAVEN_VERSIONS[@]}"; do
    download "$BASE_URL/jvm/maven/maven-$v.tar.gz" "$OUTPUT_DIR/jvm/maven/maven-$v.tar.gz"
done
download "$BASE_URL/jvm/jvm-common.tgz" "$OUTPUT_DIR/jvm/jvm-common.tgz"
download "$BASE_URL/jvm/pgconfig.jar" "$OUTPUT_DIR/jvm/pgconfig.jar"
download "$BASE_URL/java/stdlib.sh" "$OUTPUT_DIR/java/stdlib.sh"

echo ""
echo "=== Downloading Python packages ==="
if [ "$ARCH" = "amd64" ]; then
    PYTHON_VERSIONS=("python-2.7.18" "python-3.5.6" "python-3.6.15" "python-3.7.16" "python-3.8.16" "python-3.9.16")
else
    PYTHON_VERSIONS=("python-2.7.18-arm64" "python-3.5.6-arm64" "python-3.6.15-arm64" "python-3.7.16-arm64" "python-3.8.16-arm64" "python-3.9.16-arm64")
fi
for v in "${PYTHON_VERSIONS[@]}"; do
    download "$BASE_URL/python/jammy-22/runtimes/$v.tar.gz" "$OUTPUT_DIR/python/jammy-22/runtimes/$v.tar.gz"
done

echo ""
echo "=== Downloading Go packages ==="
GO_VERSIONS=("go1.12.17" "go1.13.15" "go1.14.15" "go1.15.15" "go1.16.15" "go1.17.13" "go1.18.10" "go1.19.9" "go1.20.4" "go1.21.13" "go1.22.12" "go1.23.12" "go1.24.7" "go1.25.1")
if [ "$ARCH" = "amd64" ]; then
    GO_ARCH="linux-amd64"
else
    GO_ARCH="linux-arm64"
    # arm64 只支持较新版本
    GO_VERSIONS=("go1.16.15" "go1.17.13" "go1.18.10" "go1.19.9" "go1.20.4" "go1.21.13" "go1.22.12" "go1.23.12" "go1.24.7" "go1.25.1")
fi
for v in "${GO_VERSIONS[@]}"; do
    download "$BASE_URL/go/$v.$GO_ARCH.tar.gz" "$OUTPUT_DIR/go/$v.$GO_ARCH.tar.gz"
done

echo ""
echo "=== Downloading Node.js packages ==="
NODE_VERSIONS=("v11.15.0" "v12.22.12" "v13.14.0" "v14.21.3" "v15.14.0" "v16.15.0" "v16.20.0" "v17.9.1" "v18.16.0" "v19.9.0" "v20.0.0" "v20.19.5" "v21.7.3" "v22.19.0" "v23.11.1" "v24.8.0")
for v in "${NODE_VERSIONS[@]}"; do
    download "$BASE_URL/nodejs/node/release/$NODE_ARCH/node-$v-$NODE_ARCH.tar.gz" \
        "$OUTPUT_DIR/nodejs/node/release/$NODE_ARCH/node-$v-$NODE_ARCH.tar.gz"
done
# Yarn
YARN_VERSIONS="v1.9.4"
download "$BASE_URL/nodejs/yarn/release/yarn-$YARN_VERSIONS.tar.gz" "$OUTPUT_DIR/nodejs/yarn/release/yarn-$YARN_VERSIONS.tar.gz"


echo ""
echo "=== Downloading Static packages (Nginx/Apache) ==="
if [ "$ARCH" = "amd64" ]; then
    download "$BASE_URL/static/r6d/nginx/nginx-1.22.1-x86-64-ubuntu-22.04.2.tar.gz" \
        "$OUTPUT_DIR/static/r6d/nginx/nginx-1.22.1-x86-64-ubuntu-22.04.2.tar.gz"
    download "$BASE_URL/static/apache-2.2.19.tar.gz" "$OUTPUT_DIR/static/apache-2.2.19.tar.gz"
else
    download "$BASE_URL/static/r6d/nginx/nginx-1.22.1-arm-ubuntu-22.04.2.tar.gz" \
        "$OUTPUT_DIR/static/r6d/nginx/nginx-1.22.1-arm-ubuntu-22.04.2.tar.gz"
    download "$BASE_URL/static/apache-2.2.19-arm64.tar.gz" "$OUTPUT_DIR/static/apache-2.2.19-arm64.tar.gz"
fi

echo ""
echo "=== Downloading Java Agents ==="
# Pinpoint
download "$BASE_URL/java/pinpoint/pinpoint-agent-2.0.3.tar.gz" "$OUTPUT_DIR/java/pinpoint/pinpoint-agent-2.0.3.tar.gz"

# Skywalking
download "$BASE_URL/java/skywalking/skywalking-agent-9.0.0.tar.gz" "$OUTPUT_DIR/java/skywalking/skywalking-agent-9.0.0.tar.gz"

# JMX Exporter
download "$BASE_URL/java/jmx-exporter/jmx_prometheus_javaagent-0.15.0.jar" "$OUTPUT_DIR/java/jmx-exporter/jmx_prometheus_javaagent-0.15.0.jar"

# Web Servers (Tomcat/Jetty)
download "$BASE_URL/java/webapp-runner/webapp-runner-7.0.57.2.jar" "$OUTPUT_DIR/java/webapp-runner/webapp-runner-7.0.57.2.jar"
download "$BASE_URL/java/webapp-runner/webapp-runner-7.0.91.0.jar" "$OUTPUT_DIR/java/webapp-runner/webapp-runner-7.0.91.0.jar"
download "$BASE_URL/java/webapp-runner/webapp-runner-8.0.18.0-M1.jar" "$OUTPUT_DIR/java/webapp-runner/webapp-runner-8.0.18.0-M1.jar"
download "$BASE_URL/java/webapp-runner/webapp-runner-8.0.52.0.jar" "$OUTPUT_DIR/java/webapp-runner/webapp-runner-8.0.52.0.jar"
download "$BASE_URL/java/webapp-runner/webapp-runner-8.5.5.2.jar" "$OUTPUT_DIR/java/webapp-runner/webapp-runner-8.5.5.2.jar"
download "$BASE_URL/java/webapp-runner/webapp-runner-8.5.38.0.jar" "$OUTPUT_DIR/java/webapp-runner/webapp-runner-8.5.38.0.jar"
download "$BASE_URL/java/webapp-runner/webapp-runner-9.0.16.0.jar" "$OUTPUT_DIR/java/webapp-runner/webapp-runner-9.0.16.0.jar"
download "$BASE_URL/java/jetty-runner/jetty-runner-7.5.4.v20111024.jar" "$OUTPUT_DIR/java/jetty-runner/jetty-runner-7.5.4.v20111024.jar"
download "$BASE_URL/java/jetty-runner/jetty-runner-9.4.0.v20161208.jar" "$OUTPUT_DIR/java/jetty-runner/jetty-runner-9.4.0.v20161208.jar"

echo ""
echo "=== Downloading PHP packages ==="
PHP_VERSIONS=("8.1.18" "8.2.5")
if [ "$ARCH" = "amd64" ]; then
    for v in "${PHP_VERSIONS[@]}"; do
        download "$BASE_URL/php-new/dist-heroku-22-stable/php-min-$v.tar.gz" "$OUTPUT_DIR/php-new/dist-heroku-22-stable/php-min-$v.tar.gz"
        download "$BASE_URL/php-new/dist-heroku-22-stable/composer-2.5.5.tar.gz" "$OUTPUT_DIR/php-new/dist-heroku-22-stable/composer-2.5.5.tar.gz"
    done
else
    for v in "${PHP_VERSIONS[@]}"; do
        download "$BASE_URL/php-arm64/dist-heroku-22-stable/php-$v.tar.gz" "$OUTPUT_DIR/php-arm64/dist-heroku-22-stable/php-$v.tar.gz"
        download "$BASE_URL/php-arm64/dist-heroku-22-stable/composer-2.5.5.tar.gz" "$OUTPUT_DIR/php-arm64/dist-heroku-22-stable/composer-2.5.5.tar.gz"
    done
fi

echo ""
echo "========================================"
echo "Download completed!"
echo "Architecture: $ARCH"
echo "Total size: $(du -sh "$OUTPUT_DIR" | cut -f1)"
echo "========================================"
