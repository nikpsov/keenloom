#!/bin/sh
set -e

FEED_BASE="${KEENLOOM_FEED_URL:-https://nikpsov.github.io/keenloom}"
OPKG_CONF="/opt/etc/opkg/keenloom.conf"

if [ ! -x /opt/bin/opkg ]; then
    echo "Ошибка: Entware (/opt/bin/opkg) не найден." >&2
    exit 1
fi

detect_arch() {
    arches="$(/opt/bin/opkg print-architecture 2>/dev/null | awk '{print $2}')"
    for a in $arches; do
        case "$a" in
            aarch64-3.10) echo "aarch64-3.10"; return 0 ;;
            mipsel-3.4)   echo "mipsel-3.4";   return 0 ;;
            mips-3.4)     echo "mips-3.4";     return 0 ;;
        esac
    done
    return 1
}

ARCH="$(detect_arch)" || {
    echo "Ошибка: неподдерживаемая архитектура Entware (поддерживаются aarch64-3.10, mipsel-3.4, mips-3.4)." >&2
    exit 1
}

echo "Определена архитектура Entware: $ARCH"
mkdir -p /opt/etc/opkg
echo "src/gz keenloom ${FEED_BASE}/${ARCH}" > "$OPKG_CONF"

echo "Обновление списков пакетов opkg..."
/opt/bin/opkg update

echo "Установка keenloom..."
/opt/bin/opkg install keenloom

LAN_IP="$(/opt/sbin/ip -4 addr show br0 2>/dev/null | sed -n 's/.*inet \([0-9.]*\)\/.*/\1/p' | head -n 1)"
[ -n "$LAN_IP" ] || LAN_IP="192.168.1.1"
LISTEN_PORT=""
if [ -r /opt/etc/keenloom/settings.json ]; then
    LISTEN_PORT="$(sed -n 's/.*"listenPort"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p' /opt/etc/keenloom/settings.json | head -n 1)"
fi
[ -n "$LISTEN_PORT" ] || LISTEN_PORT="7780"
echo ""
echo "Готово! Web UI keenloom: http://${LAN_IP}:${LISTEN_PORT}"
echo "Вход по логину и паролю администратора Keenetic."
