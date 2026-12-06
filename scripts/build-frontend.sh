#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
FRONTEND_DIR="$ROOT_DIR/frontend"
WEB_OUT="$ROOT_DIR/internal/api/web"

cd "$FRONTEND_DIR"
npm ci --no-audit --no-fund
npm run check
npm run build

rm -rf "$WEB_OUT"
mkdir -p "$WEB_OUT"
touch "$WEB_OUT/.gitkeep"

# Копируем статику и оставляем только .gz (embed.go прозрачно разжимает при отсутствии gzip у клиента).
cp -R "$FRONTEND_DIR/build/." "$WEB_OUT/"
find "$WEB_OUT" -type f -name '*.br' -delete

# Убеждаемся, что для каждого файла существует .gz, и удаляем несжатые оригиналы.
while IFS= read -r -d '' f; do
    case "$f" in
        *.gz|*/.gitkeep) continue ;;
    esac
    if [ ! -f "${f}.gz" ]; then
        gzip -9 -c "$f" > "${f}.gz"
    fi
    rm -f "$f"
done < <(find "$WEB_OUT" -type f -print0)

echo "Frontend bundled into $WEB_OUT ($(du -sh "$WEB_OUT" | awk '{print $1}'))"
