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
- `internal/netctrl/` — `/dev/net/tun`, `SCM_RIGHTS` FD-passing (`-tun-fd-sock`), композитор `netfilter.d/65-keenloom.sh` (`firewall_manager`).
- `internal/runtime/` — супервизор процессов, backoff-перезапуск и кольцевой буфер логов `RingLog` в `tmpfs`.
- `internal/components/` — реестр и менеджер модулей-компонентов (`components.json`, жизненный цикл и состояние).
- `internal/modules/vkturn/` — изолированный модуль `vk-turn` (маршруты и оркестрация инстансов, аккаунтов и ядер TURN).
- `internal/accounts/` — AES-256-GCM хранилище аккаунтов VK/MAX (ключ в `vault.key`).
- `internal/turnbroker/` — чистый Go клиент VK (`messages.getCallToken` → `calls.okcdn.ru`) и MAX (`wss://api.oneme.ru/websocket` + адаптивный LZ4 буфер → `calls.okcdn.ru`).
- `internal/extension/` — встроенное Chrome MV3 расширение с генерацией `.zip` под `origin` роутера.
- `internal/cores/` — менеджер ядер (Ed25519 + SHA-256 + атомарная распаковка `.tar.gz` с откатом).
- `internal/engines/{mrtt,qwdtt}/` — адаптеры движков `MRTT 1.5` и `qWDTT / WDTT` (`rawtun`).
- `internal/instances/` — оркестратор клиентских и серверных инстансов.
- `internal/exitreg/` — реестр активных выходов (точка будущей интеграции `sing-box`).
- `internal/updater/` — проверка `Packages.gz`, проверка SHA-256 и detached `opkg install`.
- `internal/api/` — REST API, управление компонентами (`handlers_components.go`), диагностика и санитизированный экспорт логов (`diagnostics.go`), SSE (`/api/events`) и отдача встроенного `.gz` SPA.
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

## Релизы, ветки и отслеживание upstream

### 1. Тестовые сборки веток (не `main`)

При каждом `git push` в любую ветку, кроме `main` и `gh-pages`, автоматически запускается `.github/workflows/branch-build.yml`:

```sh
git checkout -b dev   # или push в существующую ветку
git push -u origin dev
```

- Workflow прогоняет `go vet ./...`, `go test -race ./...`, собирает фронтенд и 3 `.ipk` под `aarch64-3.10`, `mipsel-3.4`, `mips-3.4` с версией вида `<next_patch>-<slug>.<commits>` (например, `0.0.16-dev.3` — автоматически от последнего релизного тега и числа коммитов с него).
- Создаётся или обновляется rolling pre-release с тегом `branch-<slug>` (например, `branch-dev`), куда загружаются `.ipk`, `branch-manifest.json` и `install-branch.sh` (устаревшие `.ipk` прошлого прогона удаляются).
- Переключиться на тестовую ветку на роутере можно в Web UI (**Настройки → Обновления**) либо одной командой по SSH:
  ```sh
  wget -qO- https://github.com/<owner>/keenloom/releases/download/branch-dev/install-branch.sh | sh
  ```

### 2. Релиз пакета keenloom (`main`)

Триггером `.github/workflows/release.yml` служит пуш тега формата `X.Y.Z` или `vX.Y.Z`:

```sh
git checkout main && git pull
git tag 0.0.15
git push origin 0.0.15
```

Workflow прогоняет тесты, собирает 3 `.ipk`, публикует GitHub Release (автоматически подтягивая описание версии из `CHANGELOG.md`) и обновляет `opkg`-фид (`Packages.gz`) на GitHub Pages. Перед тегированием перенесите изменения из `## [Unreleased]` в секцию `## [X.Y.Z] — YYYY-MM-DD` в `CHANGELOG.md`.

### 3. Мониторинг upstream и релиз ядер (`cores-*`)

- **Авто-PR от upstream:** `.github/workflows/check-upstream.yml` раз в сутки проверяет отслеживаемые пути (`watchPaths`) в `engines-specs/manifest.json`. При изменениях он создаёт или обновляет **единый PR** (`chore/upstream-cores-update`) и запускает пробную кросс-сборку ядер (`dry-run-build-cores`) под все 3 архитектуры Entware **без публикации релиза и без доступа к секрету подписи**. Артефакты `.tar.gz` можно скачать из PR и проверить на роутере до релиза.
- **Совместимость (`minKeenloomVersion`):** в `engines-specs/manifest.json` для движка можно указать минимальную версию keenloom. Если поле не задано, `cores.yml` автоматически подставляет в `cores-manifest.json` последний релизный тег пакета — если у пользователя установлен более старый keenloom, UI заблокирует установку ядра и предложит сначала обновить сам пакет.
- **Публикация ядер:** после ревью и мержа PR в `main` релиз запускается тегом `cores-YYYYMMDD` (`.github/workflows/cores.yml`):
  ```sh
  git checkout main && git pull
  git tag cores-20261207
  git push origin cores-20261207
  ```
  При наличии секрета `CORES_ED25519_PRIVATE_KEY` манифест `cores-manifest.json` подписывается через `go run ./cmd/sign-manifest`. Ядра собираются на Go `1.26.x` (во избежание бага `go1.26.0` с `futex_time64 ENOSYS` на старых MIPS-ядрах `< 5.1`). Описание релиза ядер формируется автоматически из таблицы версий в `engines-specs/manifest.json` и секции `## [cores-YYYYMMDD]` в `engines-specs/CHANGELOG.md`.
- **Генерация ключей Ed25519:**
  ```sh
  go run ./cmd/sign-manifest -keygen
  ```
  Публичный ключ (`PUBLIC_KEY_B64`) вписывается в `internal/config/settings.go`, приватный (`PRIVATE_KEY_B64`) — в GitHub Actions Secret `CORES_ED25519_PRIVATE_KEY`.
