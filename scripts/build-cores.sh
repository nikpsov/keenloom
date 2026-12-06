#!/usr/bin/env bash
set -euo pipefail

# Собирает ядра (mrtt, qwdtt) из зафиксированных коммитов engines-specs/manifest.json
# для 3 архитектур Entware (aarch64-3.10, mipsel-3.4, mips-3.4).
# Usage: build-cores.sh <engine: mrtt|qwdtt|all> [release_base_url]

TARGET="${1:-all}"
BASE_URL="${2:-https://github.com/nikpsov/keenloom/releases/latest/download}"

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
SPEC_FILE="$ROOT_DIR/engines-specs/manifest.json"
OUT_DIR="$ROOT_DIR/dist/cores"
WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT
mkdir -p "$OUT_DIR"

spec_field() {
    local engine="$1" field="$2"
    python3 - "$SPEC_FILE" "$engine" "$field" <<'PY'
import json, sys
data = json.load(open(sys.argv[1], encoding="utf-8"))
val = data.get(sys.argv[2], {}).get(sys.argv[3], "")
print(val)
PY
}

clone_pinned() {
    local repo="$1" branch="$2" rev="$3" dst="$4"
    git clone --depth 50 --branch "$branch" "https://github.com/${repo}.git" "$dst"
    if ! git -C "$dst" cat-file -e "${rev}^{commit}" 2>/dev/null; then
        git -C "$dst" fetch --depth 1 origin "$rev" || git -C "$dst" fetch --unshallow
    fi
    git -C "$dst" checkout --detach "$rev"
}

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
    local repo branch rev dir
    repo="$(spec_field mrtt repo)"
    branch="$(spec_field mrtt branch)"
    rev="$(spec_field mrtt revision)"
    dir="$WORK_DIR/mrtt"

    echo "=== Building MRTT (${repo}@${rev}) ==="
    clone_pinned "$repo" "$branch" "$rev" "$dir"
    apply_patches "$dir" "$ROOT_DIR/engines-specs/mrtt/patches"

    for ARCH in aarch64-3.10 mipsel-3.4 mips-3.4; do
        local stage="$WORK_DIR/stage-mrtt-$ARCH"
        mkdir -p "$stage"
        build_go_bin "$dir" "./server" "$ARCH" "$stage/mrtt-server"
        build_go_bin "$dir/go_client" "." "$ARCH" "$stage/mrtt-client"
        build_go_bin "$dir/mdtt" "./cmd/client" "$ARCH" "$stage/mdtt-client"
        tar --format=ustar --numeric-owner --owner=0 --group=0 -C "$stage" \
            -czf "$OUT_DIR/keenloom-core-mrtt-${ARCH}.tar.gz" mrtt-server mrtt-client mdtt-client
    done
}

build_qwdtt() {
    local repo branch rev dir
    repo="$(spec_field qwdtt repo)"
    branch="$(spec_field qwdtt branch)"
    rev="$(spec_field qwdtt revision)"
    dir="$WORK_DIR/qwdtt"

    echo "=== Building qWDTT (${repo}@${rev}) ==="
    clone_pinned "$repo" "$branch" "$rev" "$dir"
    apply_patches "$dir" "$ROOT_DIR/engines-specs/qwdtt/patches"

    local srv_dir="" srv_pkg="" cli_dir="" cli_pkg=""
    if [ -d "$dir/server" ] && ls "$dir/server"/*.go >/dev/null 2>&1; then
        srv_dir="$dir"
        srv_pkg="./server"
    elif [ -f "$dir/server.go" ]; then
        srv_dir="$dir"
        srv_pkg="./server.go"
    fi
    if [ -d "$dir/go_client" ] && ls "$dir/go_client"/*.go >/dev/null 2>&1; then
        cli_dir="$dir/go_client"
        cli_pkg="."
    elif [ -d "$dir/client" ] && ls "$dir/client"/*.go >/dev/null 2>&1; then
        cli_dir="$dir"
        cli_pkg="./client"
    elif [ -f "$dir/client.go" ]; then
        cli_dir="$dir"
        cli_pkg="./client.go"
    fi

    if [ -z "$srv_pkg" ] && [ -z "$cli_pkg" ]; then
        echo "WARN: qwdtt Go targets not found in ${repo}@${rev}; skipping qwdtt" >&2
        return 0
    fi

    # Upstream proxy-turn-vk-android может не коммитить go.sum в go_client/
    if [ -n "$srv_dir" ] && [ -f "$srv_dir/go.mod" ] && [ ! -f "$srv_dir/go.sum" ]; then
        (cd "$srv_dir" && go mod tidy)
    fi
    if [ -n "$cli_dir" ] && [ -f "$cli_dir/go.mod" ] && [ ! -f "$cli_dir/go.sum" ]; then
        (cd "$cli_dir" && go mod tidy)
    fi

    for ARCH in aarch64-3.10 mipsel-3.4 mips-3.4; do
        local stage="$WORK_DIR/stage-qwdtt-$ARCH"
        mkdir -p "$stage"
        local files=()
        if [ -n "$srv_pkg" ]; then
            build_go_bin "$srv_dir" "$srv_pkg" "$ARCH" "$stage/qwdtt-server"
            files+=(qwdtt-server)
        fi
        if [ -n "$cli_pkg" ]; then
            build_go_bin "$cli_dir" "$cli_pkg" "$ARCH" "$stage/qwdtt-client"
            files+=(qwdtt-client)
        fi
        tar --format=ustar --numeric-owner --owner=0 --group=0 -C "$stage" \
            -czf "$OUT_DIR/keenloom-core-qwdtt-${ARCH}.tar.gz" "${files[@]}"
    done
}

case "$TARGET" in
    mrtt)  build_mrtt ;;
    qwdtt) build_qwdtt ;;
    all)
        build_mrtt
        build_qwdtt
        ;;
    *)
        echo "Unsupported target: $TARGET (expected mrtt|qwdtt|all)" >&2
        exit 1
        ;;
esac

echo "Cores built into $OUT_DIR (base url: $BASE_URL)"
ls -lh "$OUT_DIR"
