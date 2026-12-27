#!/usr/bin/env bash
# Запуск только в одноразовом контейнере. На хосте opkg не вызывается.
set -euo pipefail
ipk="${1:?usage: test-opkg-upgrade.sh /path/to/entware-x64-opkg.ipk}"
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -f "$work/opkg.ipk"; rmdir "$work"' EXIT
cp "$ipk" "$work/opkg.ipk"

test_script="$(cat <<'TEST'
cd /tmp
tar --no-same-owner -xf -
cd /
tar -xOzf /tmp/opkg.ipk ./data.tar.gz | tar -xz
mkdir -p /opt/tmp /opt/var/lock /opt/etc
printf 'dest root /\narch aarch64-3.10 150\n' >/opt/etc/opkg.conf
export PATH=/opt/bin:$PATH
# Одинаковые для проверяемых версий prerm и postinst. Вместо демона и
# init-скрипта записываем вызовы, чтобы не изменять сетевое состояние.
mkdir -p /tmp/ipk/CONTROL /tmp/ipk/data/opt/bin /tmp/ipk/data/opt/etc/init.d /opt/var/opkg-lists /opt/var/lib/opkg /opt/etc/keenloom/modules/vk-turn /feed
cd /tmp/ipk
printf '#!/bin/sh\necho "$1" >>/actions\n' >data/opt/bin/keenloom
cp data/opt/bin/keenloom data/opt/etc/init.d/S99keenloom
chmod 755 data/opt/bin/keenloom data/opt/etc/init.d/S99keenloom
cp /tmp/CONTROL/prerm /tmp/CONTROL/postinst CONTROL/
chmod 755 CONTROL/*
printf '2.0\n' >debian-binary
tar -C data -czf data.tar.gz ./opt
pack(){
 printf 'Package: keenloom\nVersion: %s\nArchitecture: aarch64-3.10\nDescription: dry run\n' "$1" >CONTROL/control
 tar -C CONTROL -czf control.tar.gz control prerm postinst
 tar -czf "$2" ./debian-binary ./control.tar.gz ./data.tar.gz
}
pack 0.2.9 /feed/keenloom.ipk
cp CONTROL/control /feed/Packages
printf 'Filename: keenloom.ipk\nSize: %s\nSHA256sum: %s\n\n' "$(stat -c %s /feed/keenloom.ipk)" "$(sha256sum /feed/keenloom.ipk|cut -d' ' -f1)" >>/feed/Packages
printf 'src local file:///feed\nlists_dir ext /opt/var/opkg-lists\n' >>/opt/etc/opkg.conf
opkg update
for v in 0.2.7 0.2.8-dev.18 0.2.8-dev.19 0.2.8~dev.20 0.2.8~dev.21 0.2.8~dev.22 0.2.8~dev.23; do
 pack "$v" /tmp/old.ipk
 opkg --force-downgrade install /tmp/old.ipk
 opkg list-installed | grep -Fx "keenloom - $v" >/dev/null
 printf '%s\n' "$v" >/opt/etc/keenloom/settings.json
 echo sample >/opt/etc/keenloom/modules/vk-turn/instances.json
 : >/actions
 opkg upgrade keenloom
 opkg list-installed | grep -Fx "keenloom - 0.2.9" >/dev/null
 grep -Fx "$v" /opt/etc/keenloom/settings.json >/dev/null
 grep -Fx sample /opt/etc/keenloom/modules/vk-turn/instances.json >/dev/null
 grep -Fx -- -snapshot-pre-update /actions >/dev/null
 grep -Fx restart /actions >/dev/null
 echo "PASS $v"
done
TEST
)"
tar -cf - -C "$work" opkg.ipk -C "$root/entware" CONTROL/prerm CONTROL/postinst |
    MSYS_NO_PATHCONV=1 docker run --rm -i --pull=never --network=none --cap-drop=ALL \
      --security-opt=no-new-privileges golang:1.26.4-bookworm sh -ec "$test_script"
