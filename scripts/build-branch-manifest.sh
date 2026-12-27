#!/usr/bin/env bash
set -euo pipefail

# Генерирует branch-manifest.json и install-branch.sh для pre-release сборки любой ветки.
# Usage: build-branch-manifest.sh <branch> <slug> <tag> <version> <commit> <repo> <ipk_dir>

BRANCH="${1:?usage: build-branch-manifest.sh <branch> <slug> <tag> <version> <commit> <repo> <ipk_dir>}"
SLUG="${2:?missing slug}"
TAG="${3:?missing tag}"
VERSION="${4:?missing version}"
COMMIT="${5:?missing commit}"
REPO="${6:?missing repo}"
IPK_DIR="${7:?missing ipk_dir}"

BUILT_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
MANIFEST="$IPK_DIR/branch-manifest.json"
INSTALLER="$IPK_DIR/install-branch.sh"

FILE_VERSION="${VERSION//\~/-}"
python3 - "$BRANCH" "$SLUG" "$TAG" "$VERSION" "$COMMIT" "$BUILT_AT" "$IPK_DIR" "$MANIFEST" "$FILE_VERSION" <<'PY'
import hashlib, json, os, sys

branch, slug, tag, version, commit, built_at, ipk_dir, out_path, file_version = sys.argv[1:10]
arches = ["aarch64-3.10", "mipsel-3.4", "mips-3.4"]
packages = {}

for arch in arches:
    fname = f"keenloom_{file_version}_{arch}.ipk"
    fpath = os.path.join(ipk_dir, fname)
    if not os.path.isfile(fpath):
        raise SystemExit(f"ERROR: missing expected IPK: {fpath}")
    h = hashlib.sha256()
    with open(fpath, "rb") as f:
        for chunk in iter(lambda: f.read(65536), b""):
            h.update(chunk)
    packages[arch] = {
        "filename": fname,
        "size": os.path.getsize(fpath),
        "sha256": h.hexdigest(),
    }

manifest = {
    "branch": branch,
    "slug": slug,
    "tag": tag,
    "version": version,
    "commit": commit[:7],
    "builtAt": built_at,
    "packages": packages,
}

with open(out_path, "w", encoding="utf-8") as f:
    json.dump(manifest, f, ensure_ascii=False, indent=2)
    f.write("\n")

print(f"Generated {out_path} for branch={branch} version={version}")
PY

cat > "$INSTALLER" <<EOF
#!/bin/sh
set -e

# Однострочная установка тестовой сборки keenloom из ветки: ${BRANCH} (${VERSION})
REPO="${REPO}"
TAG="${TAG}"
VERSION="${VERSION}"
BASE_URL="https://github.com/\${REPO}/releases/download/\${TAG}"

if [ ! -x /opt/bin/opkg ]; then
    echo "Ошибка: Entware (/opt/bin/opkg) не найден." >&2
    exit 1
fi

detect_arch() {
    arches="\$(/opt/bin/opkg print-architecture 2>/dev/null | awk '{print \$2}')"
    for a in \$arches; do
        case "\$a" in
            aarch64-3.10) echo "aarch64-3.10"; return 0 ;;
            mipsel-3.4)   echo "mipsel-3.4";   return 0 ;;
            mips-3.4)     echo "mips-3.4";     return 0 ;;
        esac
    done
    return 1
}

ARCH="\$(detect_arch)" || {
    echo "Ошибка: неподдерживаемая архитектура Entware." >&2
    exit 1
}

FILE="keenloom_${FILE_VERSION}_\${ARCH}.ipk"
WORK="\$(mktemp -d /tmp/keenloom-install.XXXXXX)"
trap 'rm -f "\$WORK/package.ipk" "\$WORK/SHA256SUMS.txt"; rmdir "\$WORK"' EXIT
TMP_IPK="\$WORK/package.ipk"

echo "Ветка: ${BRANCH} | Версия: \${VERSION} | Архитектура: \${ARCH}"
echo "Скачивание \${BASE_URL}/\${FILE}..."
wget -qO "\$TMP_IPK" "\${BASE_URL}/\${FILE}"

wget -qO "\$WORK/SHA256SUMS.txt" "\$BASE_URL/SHA256SUMS.txt"
SUM="\$(awk -v file="\$FILE" '\$2 == file || \$2 == "*" file { print \$1 }' "\$WORK/SHA256SUMS.txt")"
[ -n "\$SUM" ] && echo "\$SUM  \$TMP_IPK" | sha256sum -c - || {
    echo "Ошибка проверки SHA-256 пакета. Установка отменена." >&2
    exit 1
}

echo "Установка пакета через opkg..."
/opt/bin/opkg install --force-reinstall --force-downgrade "\$TMP_IPK"

echo "Готово! Установлена сборка ветки ${BRANCH} (\${VERSION})."
echo "Далее можно переключать ветки прямо в Web UI: Настройки -> Обновления."
EOF
chmod 755 "$INSTALLER"
echo "Generated $INSTALLER"
