# Руководство разработчика (`DEVELOPMENT.md`)

## Требования к окружению

- **Go 1.25+** (статическая кросс-компиляция `CGO_ENABLED=0` для `arm64`, `mipsle`, `mips` — без внешних C-тулчейнов)
- **Node.js 22+ / npm 10+** (сборка фронтенда Svelte 5 + Tailwind CSS v4)
- **bash / GNU tar / gzip** (для упаковки `.ipk` через `scripts/build-ipk.sh`; на Windows — Git Bash или WSL)

## Архитектура проекта

- `cmd/keenloom/` — точка входа демона, адаптивный GC/GOMEMLIMIT, CLI-флаги, `--cleanup`.
- `internal/config/` — пути и атомарное JSON-хранилище (`tmp + fsync + rename`).
- `internal/auth/` — аутентификация через локальный `/auth` роутера Keenetic (`x-ndw2` и `x-ndw4-interactive`), cookie-сессии и `RouterLimiter`.
- `internal/api/` — HTTP REST API, SSE (`/api/events`) и встроенный SPA (`go:embed`).
- `internal/ndms/` — *(Этап 1)* RCI API (`HTTP` / `SCGI` / `X-NDMA-TKN`), `OpkgTun`, `/opt/etc/ndm/*.d/` хуки.
- `internal/netctrl/` — *(Этап 1)* `/dev/net/tun`, `SCM_RIGHTS`, `iptables`/`netfilter.d`.
- `internal/accounts/`, `internal/turnbroker/`, `internal/extension/` — *(Этап 2)* Vault AES-256-GCM, VK/MAX TURN Broker, MV3 расширение.
- `internal/cores/`, `internal/engines/` — *(Этапы 3–4)* менеджер ядер и адаптеры `mrtt` / `qwdtt`.
- `frontend/` — Svelte 5 + TypeScript + Tailwind v4.
- `entware/` — шаблон `.ipk`, `S99keenloom` и установщик `install.sh`.

## Локальная разработка

### 1. Сборка и запуск фронтенда (dev-режим)

```sh
cd frontend
npm install
npm run dev
```

Vite проксирует `/api` на `http://127.0.0.1:2223`.

### 2. Запуск бэкенда локально (без роутера)

Для локальной отладки на ПК предусмотрен флаг `-dev-no-auth` (отключает проверку `/auth` роутера):

```sh
go run ./cmd/keenloom -data-dir ./.dev-data -run-dir ./.dev-run -listen 127.0.0.1:2223 -dev-no-auth
```

### 3. Тесты

```sh
go test -race ./...
```

## Сборка для Keenetic (Entware)

```sh
# 1. Собрать и сжать фронтенд в internal/api/web/
./scripts/build-frontend.sh

# 2. Собрать статические бинарники Go (arm64, mipsle, mips)
./scripts/build-backend.sh 0.1.0 arm64
./scripts/build-backend.sh 0.1.0 mipsle
./scripts/build-backend.sh 0.1.0 mips

# 3. Упаковать .ipk (tar --format=ustar + ELF валидация)
./scripts/build-ipk.sh 0.1.0 aarch64-3.10
./scripts/build-ipk.sh 0.1.0 mipsel-3.4
./scripts/build-ipk.sh 0.1.0 mips-3.4
```

## Релизы и `opkg`-репозиторий

При пуше тега `v*` workflow `.github/workflows/release.yml`:
1. Собирает фронтенд и бинарники для всех 3 архитектур Entware.
2. Упаковывает и проверяет `.ipk`.
3. Генерирует индекс `Packages.gz` (`scripts/build-opkg-index.sh`).
4. Публикует артефакты в GitHub Releases и обновляет `opkg`-фид + `install.sh` на GitHub Pages.

## Правила для Entware-скриптов

- Все `*.sh`, `entware/CONTROL/*` и `S99keenloom` обязаны иметь окончания строк **LF** (зафиксировано в `.gitattributes`).
- Используйте только POSIX `/bin/sh` без bash-расширений.
- Всегда проверяйте совместимость с BusyBox (`head -n 1` вместо `head -1`, отсутствие `netstat`, явные пути `/opt/sbin/ip`, `/opt/sbin/iptables`).
