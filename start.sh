#!/bin/sh
set -eu
cd "$(dirname "$0")"

mode=${1:-auto}
case "$mode" in
  auto|--pull|--build) ;;
  *) echo "Usage: sh start.sh [--pull|--build]" >&2; exit 2 ;;
esac
if ! docker compose version >/dev/null 2>&1; then
  echo "Docker and Docker Compose v2 or later are required." >&2
  exit 1
fi
if ! docker info >/dev/null 2>&1; then
  echo "Cannot connect to Docker. Start Docker and check your permissions." >&2
  exit 1
fi
set -- -f compose.yaml
if grep -qi microsoft /proc/sys/kernel/osrelease; then
  # Preserve the original WSL volume even when the checkout is renamed.
  set -- "$@" -p litehttp -f compose.wsl.yaml
fi
remote=ghcr.io/smallds/lite-http:latest
if [ "$mode" = --pull ]; then
  docker pull "$remote"
  docker tag "$remote" lite-http:local
elif [ "$mode" = auto ] && ! docker image inspect lite-http:local >/dev/null 2>&1; then
  if docker image inspect "$remote" >/dev/null 2>&1 || docker pull "$remote"; then
    docker tag "$remote" lite-http:local
  else
    echo "Image unavailable. Building from source."
    mode=--build
  fi
fi
if [ "$mode" = --build ]; then
  docker compose "$@" build
fi
docker compose "$@" up -d --no-build --pull never --wait --wait-timeout 90
echo "Lite HTTP  http://127.0.0.1:8080/"
echo "Admin      http://127.0.0.1:8080/admin/"
echo "Setup token recovery: docker exec lite-http lite-http setup-token"
