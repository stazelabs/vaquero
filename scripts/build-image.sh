#!/usr/bin/env bash
# Builds and pushes ghcr.io/stazelabs/vaquero:{version} and :latest for
# linux/amd64 and linux/arm64 from a release's own archives in dist/
# (VAQ-296). Run by the release and image workflows after docker login and
# buildx are set up. Usage: scripts/build-image.sh vX.Y.Z
set -euo pipefail
tag="${1:?usage: build-image.sh vX.Y.Z}"
v="${tag#v}"
ctx="$(mktemp -d)"
trap 'rm -rf "$ctx"' EXIT
for arch in amd64 arm64; do
  mkdir -p "$ctx/linux/$arch"
  tar -xzf "dist/vaquero_${v}_linux_${arch}.tar.gz" -C "$ctx/linux/$arch" vaquero
done
cp Dockerfile "$ctx/Dockerfile"
docker buildx build "$ctx" \
  --platform linux/amd64,linux/arm64 \
  --tag "ghcr.io/stazelabs/vaquero:$v" \
  --tag ghcr.io/stazelabs/vaquero:latest \
  --label org.opencontainers.image.source=https://github.com/stazelabs/vaquero \
  --label "org.opencontainers.image.version=$v" \
  --label org.opencontainers.image.licenses=Apache-2.0 \
  --push
