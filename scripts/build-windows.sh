#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${VERSION:-0.1.0}"
GOARCH="${GOARCH:-amd64}"
OUT="$ROOT/dist/flclash-traffic-monitor-windows-${GOARCH}.exe"

mkdir -p "$ROOT/dist"

echo "Building Windows ($GOARCH) v$VERSION..."
(
  cd "$ROOT"
  CGO_ENABLED=0 GOOS=windows GOARCH="$GOARCH" \
    go build -trimpath -ldflags="-s -w -H=windowsgui -X main.Version=$VERSION" \
    -o "$OUT" ./cmd/flclash-monitor
)

echo "Built: $OUT"
