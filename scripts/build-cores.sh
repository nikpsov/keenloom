#!/usr/bin/env bash
set -euo pipefail

# Собирает ядра (mrtt, qwdtt) из зафиксированных коммитов engines-specs/manifest.json
# для 3 архитектур Entware (aarch64-3.10, mipsel-3.4, mips-3.4) и генерирует cores-manifest.json.
# Usage: build-cores.sh <engine: mrtt|qwdtt|all> <release_base_url>

TARGET="${1:-all}"
BASE_URL="${2:-https://github.com/nikpsov/keenloom/releases/latest/download}"

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
OUT_DIR="$ROOT_DIR/dist/cores"
WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT
mkdir -p "$OUT_DIR"

apply_patches() {
    local repo_dir="$1" patch_dir="$2"
    [ -d "$patch_dir" ] || return 0
    shopt -s nullglob
    for p in "$patch_dir"/*.patch; do
        echo "Applying patch $(basename "$p")..."
        git -C "$repo_dir" apply "$p"
    done
    shopt -u nullglob
}

build_go_bin() {
    local src_dir="$1" pkg="$2" arch="$3" out_file="$4"
    local go_env=(CGO_ENABLED=0 GOOS=linux)
    case "$arch" in
        aarch64-3.10) go_env+=(GOARCH=arm64) ;;
        mipsel-3.4)   go_env+=(GOARCH=mipsle GOMIPS=softfloat) ;;
        mips-3.4)     go_env+=(GOARCH=mips GOMIPS=softfloat) ;;
        *) echo "Unsupported arch: $arch" >&2; exit 1 ;;
    esac
    (cd "$src_dir" && env "${go_env[@]}" go build -trimpath -ldflags="-s -w -buildid=" -o "$out_file" "$pkg")
}

build_mrtt() {
    local rev="b99c4e3"
    local repo="$WORK_DIR/MRTT"
    git clone --depth 50 --branch stable https://github.com/ttrroyy/MRTT.git "$repo"
    git -C "$repo" checkout "$rev"
    apply_patches "$repo" "$ROOT_DIR/engines-specs/mrtt/patches"

    for ARCH in aarch64-3.10 mipsel-3.4 mips-3.4; do
        local stage="$WORK_DIR/stage-mrtt-$ARCH"
        mkdir -p "$stage"
        build_go_bin "$repo" "./server" "$ARCH" "$stage/mrtt-server"
        build_go_bin "$repo/go_client" "." "$ARCH" "$stage/mrtt-client"
        build_go_bin "$repo/mdtt" "./cmd/client" "$ARCH" "$stage/mdtt-client"
        tar --format=ustar --numeric-owner --owner=0 --group=0 -C "$stage" \
            -czf "$OUT_DIR/keenloom-core-mrtt-${ARCH}.tar.gz" mrtt-server mrtt-client mdtt-client
    done
}

if [ "$TARGET" = "mrtt" ] || [ "$TARGET" = "all" ]; then
    build_mrtt
fi

echo "Cores built into $OUT_DIR (base url: $BASE_URL)"
ls -lh "$OUT_DIR"
