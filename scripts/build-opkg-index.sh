#!/usr/bin/env bash
set -euo pipefail

# Генерирует opkg-индекс (Packages и Packages.gz) для статического фида (GitHub Pages).
# Usage: build-opkg-index.sh <ipk_dir> <site_out_dir>

IPK_DIR="${1:?usage: build-opkg-index.sh <ipk_dir> <site_out_dir>}"
SITE_DIR="${2:?usage: build-opkg-index.sh <ipk_dir> <site_out_dir>}"
ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"

mkdir -p "$SITE_DIR"
touch "$SITE_DIR/.nojekyll"
cp "$ROOT_DIR/entware/install.sh" "$SITE_DIR/install.sh"

cat > "$SITE_DIR/index.html" <<'EOF'
<!doctype html>
<html lang="ru">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>keenloom — Entware OPKG Feed</title>
  <style>
    body { font-family: system-ui, -apple-system, sans-serif; max-width: 720px; margin: 48px auto; padding: 0 16px; line-height: 1.6; color: #1f2328; }
    pre { background: #f6f8fa; padding: 12px 16px; border-radius: 8px; overflow-x: auto; }
    a { color: #0969da; }
  </style>
</head>
<body>
  <h1>keenloom — OPKG-репозиторий для Entware</h1>
  <p>Установка на Keenetic / Netcraze (KeeneticOS 5.x + Entware):</p>
  <pre><code>wget -qO- https://nikpsov.github.io/keenloom/install.sh | sh</code></pre>
  <h2>Файлы фида</h2>
  <ul>
    <li><a href="./install.sh">install.sh</a></li>
    <li><a href="./aarch64-3.10/Packages">aarch64-3.10/Packages</a></li>
    <li><a href="./mipsel-3.4/Packages">mipsel-3.4/Packages</a></li>
    <li><a href="./mips-3.4/Packages">mips-3.4/Packages</a></li>
  </ul>
  <p><a href="https://github.com/nikpsov/keenloom">Исходный код и документация на GitHub</a></p>
</body>
</html>
EOF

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
