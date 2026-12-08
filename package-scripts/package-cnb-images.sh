#!/bin/bash
# Rainbond CNB 构建镜像打包脚本
# 拉取 CNB builder/run 镜像，按架构打包为 zst 格式
# Multiarch entry point: ./package-cnb-images-multiarch.sh

set -euo pipefail

IMAGE_DOMAIN=registry.cn-hangzhou.aliyuncs.com
IMAGE_NAMESPACE=goodrain

download_image() {
  image_list=(
  "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/buildkit:v0.35.1-rainbond.1"
  "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/ubuntu-noble-builder:0.0.98-security.1"
  "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/ubuntu-noble-run:0.0.73"
)

  if [ "$1" != "arm64" ]; then
    image_list+=(
      "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/builder-jammy-full:0.3.613"
      "${IMAGE_DOMAIN}/${IMAGE_NAMESPACE}/run-jammy-full:0.1.141"
    )
  fi

  for image in "${image_list[@]}"; do
    docker pull --platform linux/"$1" "${image}"
  done

  docker save --platform linux/"$1" "${image_list[@]}" | zstd -T0 -19 -o cnb-images-"$1".tar.zst
}

upload_tos() {
  if [ ! -f tosutil ]; then
    wget -q https://m645b3e1bb36e-mrap.mrap.accesspoint.tos-global.volces.com/linux/amd64/tosutil  -O tosutil
    chmod +x tosutil
  fi
  ./tosutil config -i "$TOS_ACCESS_KEY" -k "$TOS_SECRET_KEY" -e tos-cn-beijing.volces.com -re cn-beijing
  ./tosutil cp cnb-images-"$1".tar.zst tos://rainbond-pkg/roi/cnb-images-"$1".tar.zst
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
