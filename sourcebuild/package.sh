#!/bin/bash

IMAGE_DOMAIN=registry.cn-hangzhou.aliyuncs.com
IMAGE_NAMESPACE=goodrain
ARCH=${ARCH:-amd64}

download_image() {
  image_list=(
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/buildkit:v0.35.1-rainbond.1"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/builder:stable-$ARCH"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/runner:stable-$ARCH"
    "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/rbd-resource-proxy:offline-latest"
  )

  for image in "${image_list[@]}"; do
    docker pull --platform linux/"${ARCH}" "${image}"
  done

  docker save "${image_list[@]}" | zstd -T0 -19 -o rainbond-images-sourcebuild-"${ARCH}".tar.zst

  # for image in "${image_list[@]}"; do
  #   docker rmi -f "${image}"
  # done
}

upload_tos() {
  wget https://m645b3e1bb36e-mrap.mrap.accesspoint.tos-global.volces.com/linux/amd64/tosutil && chmod +x tosutil
  ./tosutil config -i "$TOS_ACCESS_KEY" -k "$TOS_SECRET_KEY" -e tos-cn-beijing.volces.com -re cn-beijing
  ./tosutil cp rainbond-images-sourcebuild-"${ARCH}".tar.zst tos://rainbond-pkg/roi/rainbond-images-sourcebuild-"${ARCH}".tar.zst
}

build_resource_proxy() {
  docker buildx build --platform linux/amd64,linux/arm64 \
  -t registry.cn-hangzhou.aliyuncs.com/goodrain/rbd-resource-proxy:offline-latest --push .
}

download_image

upload_tos
