#!/usr/bin/env bash
set -euo pipefail

VERSION="${1:-0.1.0-dev}"
TARGET_ARCH="${2:-arm64}"
COMMIT="${GITHUB_SHA:-$(git rev-parse --short HEAD 2>/dev/null || echo none)}"
BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
OUT_DIR="$ROOT_DIR/dist/bin"
mkdir -p "$OUT_DIR"

GO_ENV=(CGO_ENABLED=0 GOOS=linux)
case "$TARGET_ARCH" in
    arm64|aarch64-3.10)
        GO_ENV+=(GOARCH=arm64)
        OUT_NAME="keenloom-aarch64-3.10"
        ;;
    mipsle|mipsel-3.4)
        GO_ENV+=(GOARCH=mipsle GOMIPS=softfloat)
        OUT_NAME="keenloom-mipsel-3.4"
        ;;
    mips|mips-3.4)
        GO_ENV+=(GOARCH=mips GOMIPS=softfloat)
        OUT_NAME="keenloom-mips-3.4"
        ;;
    *)
        echo "Unsupported arch: $TARGET_ARCH (expected arm64|mipsle|mips)" >&2
        exit 1
        ;;
esac

LDFLAGS="-s -w -buildid= \
  -X github.com/nikpsov/keenloom/internal/version.Version=${VERSION} \
  -X github.com/nikpsov/keenloom/internal/version.Commit=${COMMIT} \
  -X github.com/nikpsov/keenloom/internal/version.BuildDate=${BUILD_DATE}"

cd "$ROOT_DIR"
env "${GO_ENV[@]}" go build -trimpath -tags embed_frontend -ldflags="$LDFLAGS" -o "$OUT_DIR/$OUT_NAME" ./cmd/keenloom
echo "Built $OUT_DIR/$OUT_NAME ($(du -sh "$OUT_DIR/$OUT_NAME" | awk '{print $1}'))"
