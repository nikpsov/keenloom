#!/usr/bin/env bash
set -euo pipefail

# Собирает ядра (mrtt, qwdtt, sing-box, sing-box-lite) из зафиксированных коммитов engines-specs/manifest.json
# для 3 архитектур Entware (aarch64-3.10, mipsel-3.4, mips-3.4).
# Usage: build-cores.sh <engine: mrtt|qwdtt|sing-box|sing-box-lite|all> [release_base_url]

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

check_core() {
    local repo_dir="$1"
    local extra=()
    if [ -f "$repo_dir/go_client/rtp_streams.go" ]; then extra+=(rtp_streams.go); fi
    # Проверяем передачу буферов и сохранение состояния до кросс-сборки.
    (cd "$repo_dir/go_client" && CGO_ENABLED=0 go test -count=1 -run '^TestKeenloom' keenloom_buffers.go keenloom_buffers_test.go keenloom_wire_test.go obfs.go wrap.go "${extra[@]}")
    (cd "$repo_dir" && CGO_ENABLED=0 go test -count=1 -run '^TestKeenloom' ./server)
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

package_core() {
    local engine="$1" arch="$2" stage="$3"
    local client=("$engine-client")
    if [ "$engine" = mrtt ]; then client+=(mdtt-client); fi
    local prefix="$OUT_DIR/keenloom-core-$engine-$arch"
    local opts=(--format=ustar --numeric-owner --owner=0 --group=0 -C "$stage")
    tar "${opts[@]}" -czf "$prefix.tar.gz" "$engine-server" "${client[@]}"
    tar "${opts[@]}" -czf "$prefix-server.tar.gz" "$engine-server"
    tar "${opts[@]}" -czf "$prefix-client.tar.gz" "${client[@]}"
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

    check_core "$dir"
    for ARCH in aarch64-3.10 mipsel-3.4 mips-3.4; do
        local stage="$WORK_DIR/stage-mrtt-$ARCH"
        mkdir -p "$stage"
        build_go_bin "$dir" "./server" "$ARCH" "$stage/mrtt-server"
        build_go_bin "$dir/go_client" "." "$ARCH" "$stage/mrtt-client"
        build_go_bin "$dir/mdtt" "./cmd/client" "$ARCH" "$stage/mdtt-client"
        package_core mrtt "$ARCH" "$stage"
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

    if [ -z "$srv_pkg" ] || [ -z "$cli_pkg" ]; then
        echo "ERROR: missing qwdtt client or server in ${repo}@${rev}" >&2
        return 1
    fi

    # Upstream proxy-turn-vk-android может не коммитить go.sum в go_client/
    if [ -n "$srv_dir" ] && [ -f "$srv_dir/go.mod" ] && [ ! -f "$srv_dir/go.sum" ]; then
        (cd "$srv_dir" && go mod tidy)
    fi
    if [ -n "$cli_dir" ] && [ -f "$cli_dir/go.mod" ] && [ ! -f "$cli_dir/go.sum" ]; then
        (cd "$cli_dir" && go mod tidy)
    fi

    check_core "$dir"
    for ARCH in aarch64-3.10 mipsel-3.4 mips-3.4; do
        local stage="$WORK_DIR/stage-qwdtt-$ARCH"
        mkdir -p "$stage"
        build_go_bin "$srv_dir" "$srv_pkg" "$ARCH" "$stage/qwdtt-server"
        build_go_bin "$cli_dir" "$cli_pkg" "$ARCH" "$stage/qwdtt-client"
        package_core qwdtt "$ARCH" "$stage"
    done
}

build_singbox() {
    local engine="$1"
    local repo branch rev ver dir tags
    repo="$(spec_field "$engine" repo)"
    branch="$(spec_field "$engine" branch)"
    rev="$(spec_field "$engine" revision)"
    ver="$(spec_field "$engine" version)"
    dir="$WORK_DIR/$engine"

    if [ "$engine" = "sing-box-lite" ]; then
        tags="with_gvisor,with_wireguard,with_utls,with_clash_api,http2legacy,with_xhttp,with_awg,with_lx_chain,with_trusttunnel"
    else
        tags="with_gvisor,with_quic,with_wireguard,with_utls,with_clash_api,http2legacy,with_xhttp,with_awg,with_lx_chain,with_trusttunnel"
    fi

    echo "=== Building ${engine} (${repo}@${rev}, tags=${tags}) ==="
    clone_pinned "$repo" "$branch" "$rev" "$dir"
    git -C "$dir" submodule update --init --depth 1 -- submodules
    # Оба варианта собираются из одного исходника с общей проверкой загрузки.
    apply_patches "$dir" "$ROOT_DIR/engines-specs/sing-box/patches"
    if [ "$engine" = "sing-box-lite" ]; then
        apply_patches "$dir" "$ROOT_DIR/engines-specs/sing-box-lite/patches"
    fi
    (cd "$dir/common/urltest" && CGO_ENABLED=0 go test -count=1 keenloom_probe.go keenloom_probe_test.go)

    for ARCH in aarch64-3.10 mipsel-3.4 mips-3.4; do
        local stage="$WORK_DIR/stage-${engine}-${ARCH}"
        mkdir -p "$stage"
        local go_env=(CGO_ENABLED=0 GOOS=linux)
        case "$ARCH" in
            aarch64-3.10) go_env+=(GOARCH=arm64) ;;
            mipsel-3.4)   go_env+=(GOARCH=mipsle GOMIPS=softfloat) ;;
            mips-3.4)     go_env+=(GOARCH=mips GOMIPS=softfloat) ;;
            *) echo "Unsupported arch: $ARCH" >&2; exit 1 ;;
        esac
        (cd "$dir" && env "${go_env[@]}" go build \
            -trimpath \
            -tags "$tags" \
            -ldflags="-s -w -buildid= -X 'github.com/sagernet/sing-box/constant.Version=${ver}'" \
            -o "$stage/sing-box" \
            ./cmd/sing-box)
        local prefix="$OUT_DIR/keenloom-core-${engine}-${ARCH}"
        tar --format=ustar --numeric-owner --owner=0 --group=0 -C "$stage" -czf "${prefix}.tar.gz" "sing-box"
    done
}

case "$TARGET" in
    mrtt)          build_mrtt ;;
    qwdtt)         build_qwdtt ;;
    sing-box)      build_singbox sing-box ;;
    sing-box-lite) build_singbox sing-box-lite ;;
    all)
        build_mrtt
        build_qwdtt
        build_singbox sing-box
        build_singbox sing-box-lite
        ;;
    *)
        echo "Unsupported target: $TARGET (expected mrtt|qwdtt|sing-box|sing-box-lite|all)" >&2
        exit 1
        ;;
esac

echo "Cores built into $OUT_DIR (base url: $BASE_URL)"
ls -lh "$OUT_DIR"
