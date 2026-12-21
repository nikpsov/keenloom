# Правила проекта `keenloom` для AI-агента

Этот файл автоматически загружается для всего репозитория `keenloom`. Следуй этим правилам в каждой задаче.

## Для кого мы пишем

Keenloom рассчитан на людей, которые могут впервые настраивать роутер. В интерфейсе, руководствах и сообщениях об изменениях используй простой русский язык. Объясняй, что изменится для человека и его устройств. Если без технического термина не обойтись, поясни его при первом употреблении. См. [правила формулировок и подсказок](docs/architecture/keenloom-ui.md#тексты-и-подсказки).

## 1. Навигация по коду и поддержка документации (Progressive Disclosure)

Перед глубоким чтением исходников **сначала открой профильный файл из таблицы ниже** — там описаны потоки данных, контракты, пути на роутере и известные грабли. Не перебирай весь репозиторий вслепую.

При любом изменении кода, архитектуры, CLI-флагов, портов, путей, форматов ссылок/манифестов, UI-сценариев или CI/CD **обязательно обнови соответствующие документы из этой таблицы в том же изменении (PR)**:

| Изменённая / изучаемая область | Архитектура (для агента и разработчика) | Документация для пользователя |
|---|---|---|
| `internal/ndms/`, `internal/netctrl/`, `internal/engines/dns.go`, `cmd/keenloom/`, `entware/` | [network-and-ndms.md](docs/architecture/network-and-ndms.md) | [quickstart.md](docs/guide/quickstart.md), [troubleshooting.md](docs/guide/troubleshooting.md) |
| `internal/instances/`, `internal/engines/`, `internal/runtime/`, `internal/exitreg/`, `engines-specs/*/patches/` | [instances-and-engines.md](docs/architecture/instances-and-engines.md) | [quickstart.md](docs/guide/quickstart.md), [troubleshooting.md](docs/guide/troubleshooting.md) |
| `internal/auth/`, `internal/accounts/`, `internal/turnbroker/` | [auth-and-turnbroker.md](docs/architecture/auth-and-turnbroker.md) | [quickstart.md](docs/guide/quickstart.md) |
| `internal/components/`, `internal/cores/`, `internal/updater/`, `engines-specs/manifest.json`, `.github/workflows/`, `scripts/` | [modules-cores-updates.md](docs/architecture/modules-cores-updates.md), [DEVELOPMENT.md](DEVELOPMENT.md) | [README.md](README.md), [quickstart.md](docs/guide/quickstart.md) |
| `internal/api/`, `internal/modules/vkturn/`, `internal/sysmon/`, `frontend/` | [api-and-frontend.md](docs/architecture/api-and-frontend.md) | [quickstart.md](docs/guide/quickstart.md) |

- **Правило против устаревания:** в `docs/architecture/*.md` описывай потоки, контракты и инварианты; **не пиши номера строк** и не дублируй одно и то же между `README.md`, `DEVELOPMENT.md` и `docs/`.
- **Сверка перед PR/релизом:** при крупных изменениях или по запросу используй скилл [docs-sync](.agents/skills/docs-sync/SKILL.md).

Для интерфейса панели в `frontend/` сначала открой [правила Keenloom UI](frontend/AGENTS.md). Перед изменением примени [keenloom-ui](.agents/skills/keenloom-ui/SKILL.md), для нового общего элемента или расширения каталога — [ui-component](.agents/skills/ui-component/SKILL.md). После изменения и при отдельном аудите используй [ui-review](.agents/skills/ui-review/SKILL.md).

Для интерактивных макетов панели и их переноса применяй [ui-mockup](.agents/skills/ui-mockup/SKILL.md). Храни версии, исходники эксперимента, тестовые данные, сценарии и эталоны в `scratch/<раздел>/mockups/vN/`. В `frontend/tools/mockup/` допускаются только общие инструменты. До запроса на внедрение не добавляй макет в `frontend/src/` и `frontend/.storybook/`. При внедрении используй согласованный компонент и проверяй совпадение с сохранёнными эталонами.

## 2. Жёсткие инварианты проекта (не нарушать)

- **Кросс-компиляция:** строго `CGO_ENABLED=0` (`aarch64-3.10`, `mipsel-3.4`, `mips-3.4`), никаких C-зависимостей и SQLite.
- **Сборка ядер:** Go `1.26.x` (во избежание бага `futex_time64 ENOSYS` на старых MIPS-ядрах `< 5.1`).
- **Flash vs `tmpfs`:** конфиги в `/opt/etc/keenloom/` пишутся только через `config.WriteFileAtomic` (`tmp + fsync + rename`); логи и сокеты — только в `/var/run/keenloom/` (`tmpfs`).
- **Скрипты Entware / NDMS:** строго POSIX `/bin/sh` с LF-переносами; `55-keenloom.sh` — zero-fork; правила в `85-keenloom.sh` вставляются в порядке LIFO (`ensure_top_rule`), в режиме `internet` правило `ctstate DNAT ACCEPT` должно быть выше `REJECT` в `filter INPUT`.
- **Frontend:** Svelte 5 runes (`$state`, `$derived`, `$effect`), TypeScript без `any`, без внешних CDN, корректная работа в светлой/тёмной темах и на мобильных экранах.

## 3. Обработка PR от автоматики `check-upstream.yml`

Если пользователь прислал ссылку на PR (или номер PR / упоминание ветки `chore/upstream-cores-update`) от workflow `.github/workflows/check-upstream.yml`:

- **Сразу активируй и выполни** чеклист из [upstream-core-pr](.agents/skills/upstream-core-pr/SKILL.md), не спрашивая у пользователя «что делать с этим PR?».
- Вкратце: проверь статус `dry-run-build-cores`, изучи upstream diff по ссылкам из PR на предмет breaking changes (флаги CLI, формат ссылок, патчи в `engines-specs/*/patches/`, требования к Go и совместимости с адаптерами `internal/engines/`), проверь необходимость обновления `version` / `minKeenloomVersion` в `engines-specs/manifest.json` и дай чёткий вердикт с готовыми дальнейшими шагами.

## 4. Стандарт коммитов и сообщений для релиза (на русском языке)

### Формат коммитов
При создании коммитов используй **Conventional Commits** с обязательным пояснением на русском языке в теле коммита (если изменение не тривиальное):
- **Заголовок:** `<type>(<scope>): <short description in English up to 72 chars>` — **всегда на английском языке** (допустимые `type`: `feat`, `fix`, `perf`, `refactor`, `docs`, `ci`, `chore`, `test`, `build`).
- **Тело (через пустую строку):** 1–3 коротких предложения или маркированный список **на русском языке** — что именно изменено и зачем.

### Ведение `CHANGELOG.md` и сообщения для релиза
- **При каждом пользовательски значимом изменении кода** (новая функция, багфикс, заметное улучшение UX/производительности) добавляй 1 понятную строку на русском языке в секцию `## [Unreleased]` файла [CHANGELOG.md](CHANGELOG.md) (или [engines-specs/CHANGELOG.md](engines-specs/CHANGELOG.md) при изменении ядер). Внутренний шум (`ci`, `test`, `chore` без эффекта для пользователя) в changelog не включается.
- **При подготовке релиза (`X.Y.Z` или `cores-YYYYMMDD`):** перенеси изменения из `## [Unreleased]` в новую секцию версии (`## [X.Y.Z] — YYYY-MM-DD` или `## [cores-YYYYMMDD] — YYYY-MM-DD`) и оставь сверху пустую `## [Unreleased]`. Workflow `.github/workflows/release.yml` и `.github/workflows/cores.yml` автоматически извлекают нужную секцию в описание GitHub Release.
- **Стандарт и шаблоны:** обязательно используй формат из [release-notes](.agents/skills/release-notes/SKILL.md) (язык — русский, ориентация на администратора роутера, только непустые секции).
