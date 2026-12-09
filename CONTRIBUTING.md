# Участие в разработке (`CONTRIBUTING.md`)

Спасибо за интерес к `keenloom`! Перед открытием Pull Request ознакомьтесь с базовыми правилами проекта.

## Стандарты кода

- **Go:** форматирование `gofmt`, чистый `go vet ./...`, обязательное `CGO_ENABLED=0` (никаких C-зависимостей и SQLite, чтобы гарантировать сборку для `mips`/`mipsle`).
- **Frontend:** TypeScript без `any`, Svelte 5 runes (`$state`, `$derived`), соблюдение контрастности в светлой и тёмной темах, никаких внешних CDN.
- **Shell / Entware:** строго POSIX `/bin/sh` с LF-переносами строк.

## Процесс внесения изменений

1. Создайте ветку от `main` (`feat/...`, `fix/...`, `chore/...`).
2. Добавьте или обновите unit-тесты для новой логики.
3. Проверьте локально:
   - `go test ./...`
   - кросс-компиляцию для `arm64`, `mipsle`, `mips`
   - `npm run check && npm run build` в `frontend/`
4. Используйте формат коммитов Conventional Commits (`feat(auth): ...`, `fix(ndms): ...`, `docs: ...`):
   - **Заголовок:** `<type>(<scope>): <краткое описание до 72 символов>` (`feat`, `fix`, `perf`, `refactor`, `docs`, `ci`, `chore`, `test`, `build`; типовые `scope`: `auth`, `ndms`, `netctrl`, `vk-turn`, `mrtt`, `qwdtt`, `cores`, `components`, `diagnostics`, `updater`, `ui`, `entware`).
   - **Описание (body):** через пустую строку после заголовка — краткое пояснение на русском языке (что и зачем изменено).

## Лицензия вклада

Все вклады в репозиторий принимаются на условиях лицензии **GNU GPL v3.0** ([LICENSE](LICENSE)).
