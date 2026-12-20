#!/usr/bin/env bash
set -euo pipefail

export COPYFILE_DISABLE=1

VERSION="${1:?usage: build-ipk.sh <version> <aarch64-3.10|mipsel-3.4|mips-3.4>}"
ARCH="${2:?usage: build-ipk.sh <version> <aarch64-3.10|mipsel-3.4|mips-3.4>}"

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
BIN_PATH="$ROOT_DIR/dist/bin/keenloom-${ARCH}"
DIST_DIR="$ROOT_DIR/dist/ipk"
mkdir -p "$DIST_DIR"

if [ ! -f "$BIN_PATH" ] || [ ! -s "$BIN_PATH" ]; then
    echo "ERROR: binary not found or empty: $BIN_PATH" >&2
    exit 1
fi

verify_elf() {
    local bin="$1" arch="$2"
    local hdr
    hdr="$(od -An -tx1 -N20 "$bin" | tr -d ' \n')"
    if [ "${hdr:0:8}" != "7f454c46" ]; then
        echo "ERROR: $bin is not a valid ELF binary" >&2
        exit 1
    fi
    local cls="${hdr:8:2}" endian="${hdr:10:2}" mach="${hdr:36:4}"
    case "$arch" in
        aarch64-3.10)
            [ "$cls" = "02" ] && [ "$endian" = "01" ] && [ "$mach" = "b700" ] || {
                echo "ERROR: ELF arch mismatch for aarch64-3.10 (cls=$cls endian=$endian mach=$mach)" >&2
                exit 1
            }
            ;;
        mipsel-3.4)
            [ "$cls" = "01" ] && [ "$endian" = "01" ] && [ "$mach" = "0800" ] || {
                echo "ERROR: ELF arch mismatch for mipsel-3.4 (cls=$cls endian=$endian mach=$mach)" >&2
                exit 1
            }
            ;;
        mips-3.4)
            [ "$cls" = "01" ] && [ "$endian" = "02" ] && [ "$mach" = "0008" ] || {
                echo "ERROR: ELF arch mismatch for mips-3.4 (cls=$cls endian=$endian mach=$mach)" >&2
                exit 1
            }
            ;;
        *)
            echo "ERROR: unsupported arch $arch" >&2
            exit 1
            ;;
    esac
}

verify_elf "$BIN_PATH" "$ARCH"

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

mkdir -p "$WORK/CONTROL" "$WORK/data/opt/bin" "$WORK/data/opt/etc/init.d" "$WORK/data/opt/etc/keenloom"

sed -e "s|__VERSION__|${VERSION}|g" -e "s|__ARCH__|${ARCH}|g" \
    "$ROOT_DIR/entware/CONTROL/control.tmpl" > "$WORK/CONTROL/control"
cp "$ROOT_DIR/entware/CONTROL/conffiles" "$WORK/CONTROL/conffiles"
cp "$ROOT_DIR/entware/CONTROL/postinst"  "$WORK/CONTROL/postinst"
cp "$ROOT_DIR/entware/CONTROL/prerm"     "$WORK/CONTROL/prerm"
chmod 755 "$WORK/CONTROL/postinst" "$WORK/CONTROL/prerm"

cp "$BIN_PATH" "$WORK/data/opt/bin/keenloom"
if [ -n "${KEENLOOM_BUNDLE_LX:-}" ]; then
    verify_elf "$KEENLOOM_BUNDLE_LX" "$ARCH"
    install -Dm755 "$KEENLOOM_BUNDLE_LX" "$WORK/data/opt/lib/keenloom/bundled/sing-box-lx"
fi
cp "$ROOT_DIR/entware/files/opt/etc/init.d/S99keenloom" "$WORK/data/opt/etc/init.d/S99keenloom"
chmod 755 "$WORK/data/opt/bin/keenloom" "$WORK/data/opt/etc/init.d/S99keenloom"

printf '2.0\n' > "$WORK/debian-binary"

tar --format=ustar --numeric-owner --owner=0 --group=0 \
    -C "$WORK/CONTROL" -czf "$WORK/control.tar.gz" control conffiles postinst prerm

tar --format=ustar --numeric-owner --owner=0 --group=0 \
    -C "$WORK/data" -czf "$WORK/data.tar.gz" ./opt

OUT_IPK="$DIST_DIR/keenloom_${VERSION}_${ARCH}.ipk"
tar --format=ustar --numeric-owner --owner=0 --group=0 \
    -C "$WORK" -czf "$OUT_IPK" ./debian-binary ./data.tar.gz ./control.tar.gz

echo "Packaged $OUT_IPK ($(du -sh "$OUT_IPK" | awk '{print $1}'))"
