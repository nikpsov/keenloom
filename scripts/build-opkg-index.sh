#!/usr/bin/env bash
set -euo pipefail

# Генерирует opkg-индекс (Packages и Packages.gz) для статического фида (GitHub Pages).
# Usage: build-opkg-index.sh <ipk_dir> <site_out_dir>

IPK_DIR="${1:?usage: build-opkg-index.sh <ipk_dir> <site_out_dir>}"
SITE_DIR="${2:?usage: build-opkg-index.sh <ipk_dir> <site_out_dir>}"
ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"

mkdir -p "$SITE_DIR"
cp "$ROOT_DIR/entware/install.sh" "$SITE_DIR/install.sh"

for ARCH in aarch64-3.10 mipsel-3.4 mips-3.4; do
    ARCH_DIR="$SITE_DIR/$ARCH"
    mkdir -p "$ARCH_DIR"
    : > "$ARCH_DIR/Packages"

    shopt -s nullglob
    for ipk in "$IPK_DIR"/*_"${ARCH}".ipk; do
        fname="$(basename "$ipk")"
        cp "$ipk" "$ARCH_DIR/$fname"

        size="$(wc -c < "$ipk" | tr -d ' ')"
        sha="$(sha256sum "$ipk" | awk '{print $1}')"

        tmp="$(mktemp -d)"
        tar -xzf "$ipk" -C "$tmp" ./control.tar.gz
        tar -xzf "$tmp/control.tar.gz" -C "$tmp" control

        {
            cat "$tmp/control"
            echo "Filename: $fname"
            echo "Size: $size"
            echo "SHA256sum: $sha"
            echo ""
        } >> "$ARCH_DIR/Packages"
        rm -rf "$tmp"
    done
    shopt -u nullglob

    gzip -9 -c "$ARCH_DIR/Packages" > "$ARCH_DIR/Packages.gz"
    echo "Generated opkg index for $ARCH"
done
