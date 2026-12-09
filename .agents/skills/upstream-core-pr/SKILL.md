---
name: upstream-core-pr
description: >-
  Use automatically whenever the user shares a link or number of a Pull Request
  from the check-upstream.yml automation (branch chore/upstream-cores-update) or
  asks to review/handle an upstream protocol cores update PR.
---

# Обработка PR обновления upstream-ядер (`check-upstream.yml`)

Когда пользователь присылает ссылку на PR вида `https://github.com/nikpsov/keenloom/pull/<N>` (или номер PR от ветки `chore/upstream-cores-update`), сразу выполни этот сценарий без лишних вопросов.

## Шаг 1. Получить контекст PR и статус `dry-run-build-cores`

1. Прочитай описание PR, изменённые файлы и статусы проверок:
   ```sh
   gh pr view <N> --json number,title,state,headRefName,baseRefName,body,files,statusCheckRollup
   gh pr diff <N>
   ```
2. Проверь последний прогон сборки ядер для ветки PR:
   ```sh
   gh run list --branch chore/upstream-cores-update --limit 5
   ```
   - Если `dry-run-build-cores` (`.github/workflows/cores.yml`) упал — скачай лог ошибки (`gh run view <run_id> --log-failed`) и определи причину (конфликт патча из `engines-specs/<engine>/patches/`, ошибка компиляции Go, изменившаяся структура пакетов upstream).
   - Если прошёл успешно — зафиксируй ссылку на прогон и наличие артефактов `keenloom-cores-<run_number>` (`.tar.gz` под `aarch64-3.10`, `mipsel-3.4`, `mips-3.4`).

## Шаг 2. Проанализировать upstream diff

Из тела PR возьми ссылки `compare/<old_sha>...<new_sha>` для каждого обновлённого элемента (`mrtt`, `qwdtt`, `extension_ref`) и изучи изменения в upstream (`gh api repos/<owner>/<repo>/compare/<old>...<new>`):

- **Для `mrtt` и `qwdtt`:**
  1. Не изменились ли CLI-флаги, аргументы или переменные окружения?
  2. Не изменился ли формат ссылок (`mrtt://`, `qwdtt://`, `wdtt://`) или JSON/параметры?
  3. Не изменились ли имена бинарников или пути сборки (`scripts/build-cores.sh`)?
  4. Совместимы ли изменения с адаптерами `internal/engines/mrtt/adapter.go` и `internal/engines/qwdtt/adapter.go`?
  5. Актуальны ли патчи в `engines-specs/<engine>/patches/`?
- **Для `extension_ref`:**
  1. Что изменилось в `panel/web/extension/` или `scripts/protocol-sources.json`?
  2. Нужно ли перенести какие-то правки во встроенное расширение `internal/extension/`?

## Шаг 3. Проверить `version` и `minKeenloomVersion` в `engines-specs/manifest.json`

Бот `check-upstream.yml` обновляет только `revision`, но **не меняет** `version` и `minKeenloomVersion`. Проверь:

- Если обновился `mrtt` или `qwdtt`, нужно ли поднять поле `version` в `engines-specs/manifest.json` (например, `1.8.0-kl2` → `1.8.0-kl3` или новую upstream-версию), чтобы Web UI увидел обновление ядер и предложил его пользователям.
- Если изменения в ядре требуют доработок в самом `keenloom`, укажи `minKeenloomVersion` (или проверь, что автоподстановка последнего тега в `cores.yml` корректна).
- При необходимости внеси правки в ветку `chore/upstream-cores-update` (или сообщи пользователю, какие именно правки нужны).

## Шаг 4. Итоговый отчёт пользователю

Выдай структурированный ответ:
1. **Что обновилось:** список движков (`old` → `new`, сколько коммитов).
2. **Анализ diff:** краткая выжимка изменений в upstream + вердикт о совместимости с `keenloom` (есть ли breaking changes, нужны ли правки в адаптерах/патчах/версии `manifest.json`).
3. **Статус сборки (`dry-run-build-cores`):** прошёл или упал (с причиной), ссылка на артефакты для теста на роутере.
4. **Следующие шаги:** готовые команды для мержа в `main` и выпуска релиза ядер тегом `cores-YYYYMMDD` (и при необходимости — шаблон описания релиза ядер по стандарту `release-notes`).
