#!/bin/bash

set -e

REPO="vadymsemeniuk/saboteur"
PLATFORMS="linux/amd64,linux/arm64"

# Setup buildx
docker buildx create --name multiarch --use 2>/dev/null || docker buildx use multiarch
docker buildx inspect --bootstrap

docker login

docker buildx build \
  --platform $PLATFORMS \
  -f docker/DockerFile \
  -t $REPO:v1.0.2 \
  -t $REPO:latest \
  --push \
  .

echo "Done. Images pushed:"
echo "  $REPO:v1.0.2"
echo "  $REPO:latest"
