#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
name=lite-http-browser-$$
fixture=lite-http-fixture-$$
vol=$(docker volume create)
go=golang:1.26.4-alpine3.23
cleanup() {
  docker rm -f "$fixture" "$name" >/dev/null 2>&1 || true
  docker volume rm "$vol" >/dev/null
}
trap cleanup EXIT
docker run --rm -v "$PWD:/src:ro" -w /src -v litehttp-go:/go -v litehttp-build:/root/.cache/go-build -v "$vol:/out" "$go" \
  sh -ec 'CGO_ENABLED=0 go test -c -o /out/app.test ./internal/app'
docker run -d --name "$name" -w /work -v "$PWD:/src" "$go" sleep 1800 >/dev/null
docker exec "$name" sh -ec 'apk add --no-cache chromium font-noto-cjk nodejs npm >/dev/null; npm install --no-audit --no-fund playwright-core@1.56.1'
docker run -d --name "$fixture" --network "container:$name" -v "$vol:/out:ro" \
  --entrypoint /out/app.test lite-http:local -test.run TestBrowser -browser >/dev/null
docker exec "$fixture" sh -ec 'for i in 1 2 3 4 5; do if wget -qO /dev/null http://127.0.0.1/admin/setup; then exit 0; fi; sleep 1; done; exit 1'
docker exec "$fixture" cat /tmp/browser-token | docker exec -i "$name" sh -c 'NODE_PATH=/work/node_modules node /src/docker/browser.cjs'
