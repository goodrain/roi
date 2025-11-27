#!/bin/bash

VERSION=${VERSION:-v6.4.0-release}
IMAGE_DOMAIN=registry.cn-hangzhou.aliyuncs.com
IMAGE_NAMESPACE=goodrain

SHORT_VERSION=$(echo "$VERSION" | sed 's/^v//' | sed 's/-release$//')

if [ "$(arch)" == "x86_64" ]; then
  ARCH="amd64"
else
  ARCH="arm64"
fi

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
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/apisix-ingress-controller:v1.8.3"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/apisix:3.9.1-debian-fix"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/local-path-provisioner:v0.0.30"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/minio:RELEASE.2023-10-24T04-42-36Z"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/rbd-db:8.0.19"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/registry:2.6.2"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/alpine:latest"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/mysql:8.0.40-debian-12-r5"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/nfs-subdir-external-provisioner:v4.0.2"
  )

  for image in "${image_list[@]}"; do
    docker pull --platform linux/"${ARCH}" "${image}"
  done

  docker save "${image_list[@]}" | zstd -T0 -19 -o rainbond-images-"${SHORT_VERSION}"-"${ARCH}".tar.zst

  for image in "${image_list[@]}"; do
    docker rmi -f "${image}"
  done
}

# build_roi() {
#   docker run --rm -v "$(pwd)":/workspace -w /workspace -e GOPROXY=https://goproxy.cn,direct -e GOSUMDB=sum.golang.google.cn \
#     registry.cn-hangzhou.aliyuncs.com/zqqq/golang:1.24 \
#     sh -c "go mod tidy && go build -ldflags="-s -w" -o roi main.go"
# }

upload_tos() {
  wget https://m645b3e1bb36e-mrap.mrap.accesspoint.tos-global.volces.com/linux/$ARCH/tosutil && chmod +x tosutil
  ./tosutil config -i "$TOS_ACCESS_KEY" -k "$TOS_SECRET_KEY" -e tos-cn-beijing.volces.com -re cn-beijing
  ./tosutil cp rainbond-images-"${SHORT_VERSION}"-"${ARCH}".tar.zst tos://rainbond-pkg/roi/rainbond-images-"${SHORT_VERSION}"-"${ARCH}".tar.zst
}

download_image

upload_tos