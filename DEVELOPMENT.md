# Руководство разработчика (`DEVELOPMENT.md`)

## Требования к окружению

- **Go 1.25+** (`CGO_ENABLED=0` — статическая кросс-компиляция для `arm64`, `mipsle`, `mips` без внешних C-тулчейнов)
- **Node.js 22+ / npm 10+** (сборка фронтенда Svelte 5 + Tailwind CSS v4)
- **bash / GNU tar / gzip** (для упаковки `.ipk` через `scripts/build-ipk.sh`; на Windows — Git Bash или WSL)

## Архитектура

- `cmd/keenloom/` — точка входа, адаптивный GC/GOMEMLIMIT по `/proc/meminfo`, wiring, `-cleanup`.
- `internal/config/` — пути (`/opt/etc/keenloom`, `/var/run/keenloom`) и атомарная запись (`tmp + fsync + rename`).
- `internal/auth/` — аутентификация строго через `/auth` роутера Keenetic (`x-ndw2` и `x-ndw4-interactive` Argon2id + HMAC-SHA3-512), cookie-сессии и `RouterLimiter`.
- `internal/ndms/` — 3-уровневый RCI-клиент (`HTTP` → `SCGI` → `X-NDMA-TKN`), zero-fork хуки `55-keenloom.sh`, `OpkgTun` менеджер.
- `internal/netctrl/` — `/dev/net/tun`, `SCM_RIGHTS` FD-passing (`-tun-fd-sock`), генератор `netfilter.d/65-keenloom.sh`.
- `internal/accounts/` — AES-256-GCM хранилище аккаунтов VK/MAX (ключ в `vault.key`).
- `internal/turnbroker/` — чистый Go клиент VK (`messages.getCallToken` → `calls.okcdn.ru`) и MAX (`wss://api.oneme.ru/websocket` + адаптивный LZ4 буфер → `calls.okcdn.ru`).
- `internal/extension/` — встроенное Chrome MV3 расширение с генерацией `.zip` под `origin` роутера.
- `internal/cores/` — менеджер ядер (Ed25519 + SHA-256 + атомарная распаковка `.tar.gz` с откатом).
- `internal/engines/{mrtt,qwdtt}/` — адаптеры движков `MRTT 1.5` и `qWDTT / WDTT` (`rawtun`).
- `internal/instances/` — оркестратор клиентских и серверных инстансов.
- `internal/exitreg/` — реестр активных выходов (точка будущей интеграции `sing-box`).
- `internal/updater/` — проверка `Packages.gz`, проверка SHA-256 и detached `opkg install`.
- `internal/api/` — REST API, SSE (`/api/events`) и отдача встроенного `.gz` SPA.
- `frontend/` — Svelte 5 + TypeScript + Tailwind CSS v4 (`@sveltejs/adapter-static`).

## Стратегия тестирования

В проекте применяется многоуровневая пирамида тестирования для системного сетевого ПО:

1. **Unit-тесты (table-driven, `t.TempDir()`, инъекция часов):** криптография Vault (включая AAD), кодеки ссылок (`mrtt://`, `qwdtt://`, `wdtt://`), `RouterLimiter`, `Backoff`, `RingLog`, генератор `65-keenloom.sh`, парсеры `ndmc`/`components.xml`/`Packages.gz`.
2. **Contract / Fake-тесты системных границ (`httptest.NewServer` + mock WS):**
   - `internal/auth` — эмуляция `x-ndw2` и 3-фазного `x-ndw4-interactive` (Argon2id + HMAC-SHA3-512).
   - `internal/ndms` — эмуляция RCI `/show/interface/`, рекурсивного парсера ошибок HTTP 200 и ротации спула хуков через `rename`.
   - `internal/turnbroker` — сквозной тест VK (`remixsid` → `web_token` → `calls.okcdn.ru`) и MAX (бинарный WebSocket + LZ4 + ротация токена).
   - `internal/cores` и `internal/extension` — проверка Ed25519/SHA-256, распаковки `.tar.gz` и целостности сгенерированного `.zip`.
3. **Fuzz-тесты (Go native `testing.F`):** на внешние входы (`FuzzDecodeMRTTLink`, `FuzzDecodeQWDTTLink`, `FuzzDecodeMAXAppBody`).
4. **CI-гейты:** `go vet ./...`, `go test -race -coverprofile=coverage.out ./...`, `npm run check` (`svelte-check`), кросс-сборка 3 архитектур и валидация ELF-заголовков при упаковке `.ipk`.

Запуск локально:

```sh
go vet ./...
go test -coverprofile=coverage.out ./...
go tool cover -func=coverage.out | tail -n 1
cd frontend && npm run check
```

## Локальная разработка и сборка

```sh
# 1. Собрать и сжать фронтенд в internal/api/web/
./scripts/build-frontend.sh

# 2. Собрать статические бинарники Go (arm64, mipsle, mips)
./scripts/build-backend.sh 0.1.0 aarch64-3.10
./scripts/build-backend.sh 0.1.0 mipsel-3.4
./scripts/build-backend.sh 0.1.0 mips-3.4

# 3. Упаковать .ipk (tar --format=ustar + ELF валидация) и opkg-индекс
./scripts/build-ipk.sh 0.1.0 aarch64-3.10
./scripts/build-ipk.sh 0.1.0 mipsel-3.4
./scripts/build-ipk.sh 0.1.0 mips-3.4
./scripts/build-opkg-index.sh dist/ipk dist/site
```

Локальный запуск без роутера:

```sh
go run ./cmd/keenloom -data-dir ./.dev-data -run-dir ./.dev-run -listen 127.0.0.1:7780 -dev-no-auth
```

## Релизы и отслеживание upstream

- **Релиз пакета (`0.0.1` / `v*`):** `.github/workflows/release.yml` собирает 3 `.ipk`, `Packages.gz`, публикует GitHub Release и обновляет `opkg`-фид на GitHub Pages.
- **Мониторинг upstream и авто-PR:** `.github/workflows/check-upstream.yml` раз в сутки проверяет отслеживаемые пути (`watchPaths`) в `engines-specs/manifest.json`. При изменениях он создаёт или обновляет **единый PR** (`chore/upstream-cores-update`) и запускает пробную кросс-сборку ядер (`dry-run-build-cores`) под все 3 архитектуры Entware **без публикации релиза и без доступа к секрету подписи**. Артефакты `.tar.gz` можно скачать из PR и проверить на роутере до релиза.
- **Релиз ядер (`cores-*`):** после ревью и мержа PR публикация запускается вручную тегом `cores-YYYYMMDD` (`.github/workflows/cores.yml`). При наличии секрета `CORES_ED25519_PRIVATE_KEY` манифест `cores-manifest.json` подписывается через `go run ./cmd/sign-manifest`.
- **Генерация ключей Ed25519:**
  ```sh
  go run ./cmd/sign-manifest -keygen
  ```
  Публичный ключ (`PUBLIC_KEY_B64`) вписывается в `internal/config/settings.go`, приватный (`PRIVATE_KEY_B64`) — в GitHub Actions Secret `CORES_ED25519_PRIVATE_KEY`.
