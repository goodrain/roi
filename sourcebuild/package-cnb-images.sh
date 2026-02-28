#!/bin/bash
# Rainbond CNB 构建镜像打包脚本
# 拉取 CNB builder/run 镜像，按架构打包为 zst 格式

IMAGE_DOMAIN=registry.cn-hangzhou.aliyuncs.com
IMAGE_NAMESPACE=goodrain
ARCH=${ARCH:-arm64}

image_list=(
  "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/ubuntu-noble-builder:0.0.72"
  "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/ubuntu-noble-run:0.0.50"
)

download_image() {
  for image in "${image_list[@]}"; do
    docker pull --platform linux/"${ARCH}" "${image}"
  done

  docker save "${image_list[@]}" | zstd -T0 -19 -o cnb-images-"${ARCH}".tar.zst
}

download_image
