#!/usr/bin/env bash
# Builds ./xmpp-matrix-bridge. Needs a C compiler: the bridge framework links
# SQLite through cgo (on NixOS, run this inside `nix-shell`).
set -euo pipefail
cd "$(dirname "$0")"
. ./env.sh
export CGO_ENABLED=1
TAG="$(git describe --exact-match --tags 2>/dev/null || echo unknown)"
COMMIT="$(git rev-parse HEAD 2>/dev/null || echo unknown)"
BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
go build -o xmpp-matrix-bridge \
	-ldflags "-X main.Tag=$TAG -X main.Commit=$COMMIT -X main.BuildTime=$BUILD_TIME" \
	"$@" ./cmd/xmpp-matrix-bridge
