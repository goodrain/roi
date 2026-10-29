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
    docker pull --platform linux/"$1" "${image}"
  done

  docker save "${image_list[@]}" | zstd -T0 -19 -o rainbond-images-"${SHORT_VERSION}"-"$1".tar.zst

  for image in "${image_list[@]}"; do
    docker rmi -f "${image}"
  done
}

upload_tos() {
  if [ ! -f tosutil ]; then
    wget -q https://m645b3e1bb36e-mrap.mrap.accesspoint.tos-global.volces.com/linux/amd64/tosutil  -O tosutil
    chmod +x tosutil
  fi
  ./tosutil config -i "$TOS_ACCESS_KEY" -k "$TOS_SECRET_KEY" -e tos-cn-beijing.volces.com -re cn-beijing
  ./tosutil cp rainbond-images-"${SHORT_VERSION}"-"$1".tar.zst tos://rainbond-pkg/roi/rainbond-images-"${SHORT_VERSION}"-"$1".tar.zst
}

amd64(){
  download_image amd64
  upload_tos amd64
}

arm64(){
  download_image arm64
  upload_tos arm64
}

main() {
  amd64
  arm64
}

main "$@"
