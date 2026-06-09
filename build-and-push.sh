#!/bin/bash
# Build the multi-arch image and push it to Docker Hub.
# Usage: ./build-and-push.sh X.Y.Z   (pushes vX.Y.Z and latest)

set -euo pipefail

if [ $# -ne 1 ] || [ -z "$1" ]; then
  echo "usage: $0 <version>   e.g. $0 1.0.3" >&2
  exit 1
fi

VERSION="${1#v}"
if ! [[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "error: version must look like X.Y.Z, got '$1'" >&2
  exit 1
fi

REPO="vadymsemeniuk/saboteur"
PLATFORMS="linux/amd64,linux/arm64"
TAG="v$VERSION"

# Setup buildx
docker buildx create --name multiarch --use 2>/dev/null || docker buildx use multiarch
docker buildx inspect --bootstrap

docker login

docker buildx build \
  --platform "$PLATFORMS" \
  -f docker/Dockerfile \
  --build-arg VERSION="$VERSION" \
  -t "$REPO:$TAG" \
  -t "$REPO:latest" \
  --push \
  .

echo "Done. Images pushed:"
echo "  $REPO:$TAG"
echo "  $REPO:latest"
