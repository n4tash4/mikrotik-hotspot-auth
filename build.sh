#!/usr/bin/env sh

VERSION=0.1.0

set -eu

BIN="hotspot-auth-linux-arm64"
OUT="hotspot-auth-arm64.tar"
IMAGE="hotspot-auth-mikrotik:${VERSION}-arm64"

echo ">>> Compiling ${BIN} (linux/arm64, static)"
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
  go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
  -o "${BIN}" ./cmd/hotspot-auth

echo ">>> Building image ${IMAGE}"
rm -f "${OUT}"
docker buildx build \
  --platform linux/arm64 \
  --provenance=false --sbom=false \
  --load -t "${IMAGE}" .

echo ">>> Exporting ${OUT}"
skopeo copy "docker-daemon:${IMAGE}" "docker-archive:${OUT}"

rm -f "${BIN}"
echo ">>> Done:"
ls -lh "${OUT}"
