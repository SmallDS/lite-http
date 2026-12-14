#!/bin/sh
set -eu
image=${1:-lite-http:local}
name="lite-http-smoke-$$"
volume=$(docker volume create)
cleanup() {
  docker rm -f "$name" >/dev/null 2>&1 || true
  docker volume rm "$volume" >/dev/null
}
trap cleanup EXIT
start() {
  docker run -d --name "$name" -v "$volume:/data" -p 127.0.0.1::80 "$image" >/dev/null
  port=$(docker port "$name" 80/tcp | cut -d: -f2)
  base="http://127.0.0.1:$port"
  curl --noproxy '*' -fsS --retry 10 --retry-delay 1 --retry-connrefused "$base/" >/dev/null 2>&1
}
code() {
  expected=$1
  shift
  actual=$(curl --noproxy '*' -s -o /dev/null -w '%{http_code}' "$@")
  if [ "$actual" != "$expected" ]; then echo "Expected $expected, got $actual"; exit 1; fi
}
start
code 308 "$base/admin"
code 200 "$base/admin/setup"
code 200 "$base/admin/app.js"
code 401 "$base/admin/api/status"
code 401 "$base/admin/api/download?id=missing&file=privkey.pem"
code 403 -X POST "$base/admin/api/site"
code 403 -H 'Host: example.org' -H 'X-Lite-Scheme: https' -H 'X-Forwarded-For: 127.0.0.1' "$base/admin/setup"
code 404 "$base/data/certs/"
code 404 "$base/data/config/state.json"
docker exec "$name" sh -ec '
  test "$(stat -c %a /data/config/state.json)" = 600
  test "$(stat -c %a /data/secrets)" = 700
  test "$(stat -c %u /tmp/lite-app.sock)" = 101
  grep -q "^Uid:[[:space:]]*101" /proc/1/status
  mkdir -p /data/acme/http/.well-known/acme-challenge
  echo challenge >/data/acme/http/.well-known/acme-challenge/check
  echo invalid >/tmp/bad.conf
  ! nginx -t -c /tmp/bad.conf 2>/dev/null || exit 1
  wget -qO /dev/null http://127.0.0.1/admin/
'
test "$(curl --noproxy '*' -fsS "$base/.well-known/acme-challenge/check")" = challenge
docker exec "$name" lite-http setup-token | grep -Eq '^[a-zA-Z0-9_-]{43}$'
before=$(docker exec "$name" sha256sum /data/config/state.json)
docker stop --time 10 "$name" >/dev/null
test "$(docker inspect -f '{{.State.ExitCode}}' "$name")" = 0
docker rm "$name" >/dev/null
start
test "$before" = "$(docker exec "$name" sha256sum /data/config/state.json)"
code 200 "$base/admin/setup"
echo "Smoke OK: HTTP, setup, access controls, permissions, challenge, nginx -t, SIGTERM, persistent volume"
