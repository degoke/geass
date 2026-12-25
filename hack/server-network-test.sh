#!/bin/sh
# Tests the private network between servers on real WireGuard interfaces, in one container. It takes about two minutes.
set -eu
cd "$(dirname "$0")/.."
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
arch=$(docker version --format '{{.Server.Arch}}')
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go test -p 2 -c -tags live -o "$out/servernet.test" ./pkg/servernet
docker run --rm --privileged -v "$out:/t:ro" alpine:3.22 sh -ec \
  'apk add -q iproute2 iptables wireguard-tools iputils-ping; /t/servernet.test -test.run "^TestLive$" -test.v -test.timeout 5m'
