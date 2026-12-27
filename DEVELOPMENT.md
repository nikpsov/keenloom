# Руководство разработчика

## Окружение

- Go 1.25.x для keenloom, Go 1.26.x для протокольных ядер. Для MIPS важна совместимость с Linux без `futex_time64`.
- Node.js 22 и npm для Svelte 5 и Tailwind CSS.
- Bash, GNU tar и gzip для упаковки. На Windows используйте WSL.

## Замеры нагрузки панели

```sh
CGO_ENABLED=0 go test ./internal/modules/hub ./internal/runtime ./internal/sysmon ./internal/ndms -run '^$' -bench PhaseOne -benchmem -benchtime=300ms -count=3
```

Сравнивайте медианы на одной машине и версии Go без параллельной сборки. `ProcFS/Full` и `ProcFS/Known` сравнивают полный и выборочный обход одной модели из 150 процессов. `Burst` измеряет повторные запросы с имитацией чтения. `Get` копирует настройки Хаба с пятью узлами, `Save` повторно сохраняет их, `Install` устанавливает один и тот же сетевой скрипт в один каталог. В `Trim` входит заполнение файла перед ротацией. `B/op` показывает объём выделений за операцию. Для оценки памяти процесса и скорости туннеля нужны отдельные замеры на роутере.

Контрольный замер на Windows amd64, Intel i5-11600K, Go 1.26.4, `CGO_ENABLED=0`. Медианы трёх запусков с указанными выше параметрами. Для исходной версии `2366732` использованы те же сценарии до изменения реализации.

| Операция | До | После |
|---|---:|---:|
| Получение настроек Хаба | 36,78 мкс | 2,39 мкс |
| Выделения при получении настроек Хаба | 10 914 байт | 4 352 байта |
| Повторное сохранение Хаба | 4,49 мс | 0,28 мс |
| Повторная установка одного скрипта | 6,13 мс | 0,33 мс |
| Выделения при ротации журнала | 534 464 байта | 263 939 байт |

В отдельном сравнении двух режимов текущего кода полный обход занял 23,76 мс, выборочный — 0,83 мс. Искусственное дерево каталогов на Windows отличается по стоимости чтения от Linux `/proc`. Время файловых операций зависит от накопителя и фоновой нагрузки.

Для проверки стоимости публикации события без слушателей и сбора сводок выполните `CGO_ENABLED=0 go test ./internal/api ./internal/instances -run '^$' -bench 'SSEIdle|RuntimeViews' -benchmem -count=3`. В `RuntimeViews` сравниваются два способа чтения восьми тестовых серверов, у каждого десять пользователей и 1 КиБ настроек. Тесты `./internal/statuscache` используют виртуальные часы для проверки параллельных чтений, отмены и истечения срока хранения.

## Сайт и документация

Из корня репозитория выполните `npm ci --prefix site --ignore-scripts` и `npm --prefix site run build`. Для просмотра запустите `python -m http.server 8000 --bind 127.0.0.1 --directory dist` и откройте [локальный сайт](http://127.0.0.1:8000/keenloom/). Каждая сборка пересоздаёт `dist/keenloom/`. Установщик и индексы пакетов добавляются отдельно в CI.

Редактируйте руководства в `docs/guide/`, команды установки в разделе «Установка» README. Чтобы добавить страницу, зарегистрируйте имя файла без расширения, заголовок и описание в `guides` в `site/build.mjs`. Сборка проверяет ссылки и якоря. Цвета и логотип берутся из фронтенда панели. Для повторной публикации без выпуска новой версии запустите **Actions → Website and OPKG → Run workflow** на `main`.

## Архитектура

| Область | Что искать |
|---|---|
| [Сеть и NDMS](docs/architecture/network-and-ndms.md) | RCI, OpkgTun, передача TUN, хуки, DNS и правила хаба |
| [Инстансы и движки](docs/architecture/instances-and-engines.md) | EngineAdapter, процессы, порты MRTT и qWDTT, база устройств |
| [Вход и TURN](docs/architecture/auth-and-turnbroker.md) | Сессии, Vault, VK, MAX и VK Teams |
| [Модули и обновления](docs/architecture/modules-cores-updates.md) | Установка ядер, каналы, снимки и таблица workflow |
| [API и интерфейс](docs/architecture/api-and-frontend.md) | HTTP, SSE, страницы и компоненты Svelte |

## Локальный запуск

Из корня репозитория запустите API с отдельными каталогами данных. Флаг `-dev-no-auth` отключает проверку входа, поэтому используйте только loopback.

```sh
go run ./cmd/keenloom -data-dir ./.dev-data -run-dir ./.dev-run -listen 127.0.0.1:7780 -dev-no-auth
```

Во втором терминале выполните `cd frontend && npm ci && npm run dev`. Vite перенаправляет запросы API на `127.0.0.1:7780`. Без тега `embed_frontend` сам Go-сервер отдаёт заглушку вместо панели.

## Проверки

### Панель и Storybook

Выполните из `frontend/` после `npm ci`. Для интерактивного просмотра используйте `npm run storybook`. [Карта интерфейса](docs/architecture/keenloom-ui.md) содержит образцы и правила выбора компонентов.

```sh
npm run lint:ui
npm run check
npm run check-storybook
npm run build
npm run build-storybook
npx playwright install chromium --only-shell
npm run test:visual
```

Тесты читают свежие `build/` и `storybook-static/` с диска. После правок пересоберите соответствующий каталог. Запуск Go и доступ к роутеру не нужны. Установка Chromium нужна при первом запуске и обновлении Playwright.

Для экспериментальных экранов есть [отдельный инструмент](frontend/tools/mockup/README.md). Из `frontend/` выполните `npm run mockup -- init example/v1`, затем `npm run mockup -- build example/v1`. Откройте `scratch/example/mockups/v1/preview.html`. Для макета не нужно менять рабочий маршрут или добавлять историю в Storybook.

PNG-эталоны рассчитаны на Windows с системными шрифтами. На других ОС возможны расхождения текста. Для проверки только поведения выполните `npm run test:visual -- --ignore-snapshots`. В CI задание `panel-ui` сравнивает скриншоты и сохраняет расхождения в артефакт `panel-ui-diff`.

При намеренном изменении внешнего вида сначала просмотрите различия в `frontend/test-results/`. Для согласованного изменения обновите только нужный тест, например `npm run test:visual -- --grep "390-dark.*Форма hub" --update-snapshots=changed`. Сверьте изменённые PNG в `frontend/tests/screenshots/`, затем повторите обычный запуск. Эталоны хранятся в Git.

Снимки hub, edit и fields проверяются независимо. Для проверки меню и клавиатуры выполните `npm run test:visual -- --grep "Справка|Отмена удаления"`.

### Остальные проверки

Для проверки запуска после обновления выполните `go test ./internal/instances ./internal/modules/hub ./internal/ndms -run "Autostart|ColdBoot|Routes"`. Тесты используют временное хранилище, тестовый процесс и локальную имитацию ответов Keenetic. Проверку на роутере проводите при наличии второго способа доступа.

При работе с локальными экспериментами в scratch ограничьте проверку Go пакетами `./cmd/... ./internal/...`. В чистом дереве проверяйте `./...`. Тест TestSharedPatchFiles сверяет добавленные общие файлы MRTT и qWDTT. При изменении буферов, снимков или привязки интерфейса синхронизируйте оба патча. При сборке qWDTT тест TestKeenloomAccept проверяет задержку и отмену без реального сетевого трафика.

```sh
go vet ./...
go test -race -coverprofile=coverage.out -covermode=atomic ./...
go tool cover -func=coverage.out | tail -n 1
(cd frontend && npm ci && npm run check)
```

Детектор гонок требует cgo на машине разработчика. Для пакета и ядер скрипты устанавливают `CGO_ENABLED=0`. Входные форматы проверяют `FuzzDecodeMRTTLink`, `FuzzDecodeQWDTTLink` и `FuzzDecodeMAXAppBody`.

## Сборка пакета

Задайте `VERSION` в окружении. Сначала соберите SPA, которую Go встраивает из `internal/api/web/`.

```sh
set -e
: "${VERSION:?Укажите версию пакета}"
bash scripts/build-frontend.sh
for arch in aarch64-3.10 mipsel-3.4 mips-3.4; do
  bash scripts/build-backend.sh "$VERSION" "$arch"
  bash scripts/build-ipk.sh "$VERSION" "$arch"
done
bash scripts/build-opkg-index.sh dist/ipk dist/site
```

## Релизы

### Проверка буферов MRTT и qWDTT

После применения патчей выполните в корне каждого дерева исходников с Go 1.26.x:

```sh
(cd go_client && CGO_ENABLED=0 go test keenloom_buffers.go keenloom_buffers_test.go -bench KeenloomPacket -benchmem -count=3)
CGO_ENABLED=0 go test ./server/buffers.go ./server/keenloom_buffers_test.go -bench KeenloomServerPacket -benchmem -count=3
```

Эти тесты изолированы от Linux TUN. Сравнивайте выделения на операцию после прогрева и ёмкость буфера (`capacity-B`). Для проверки передачи данных запустите клиент и сервер на Linux, сравните скорость, потери, CPU и RSS при одинаковом числе потоков и после переподключения.

Для сравнения упаковки пакетов выполните команды ниже после подготовки зависимостей. Вариант `before` выделяет новый массив, `after` получает его из пула и возвращает после упаковки. Серверный тест сравнивает поиск IPv4 по строке и четырём байтам. Это локальные микротесты без сетевого ввода-вывода.

```sh
(
  cd go_client
  set -- keenloom_buffers.go keenloom_wire_test.go obfs.go wrap.go
  if [ -f rtp_streams.go ]; then set -- "$@" rtp_streams.go; fi
  CGO_ENABLED=0 go test -mod=mod -bench KeenloomWire -benchmem -count=3 "$@"
)
# В Linux
CGO_ENABLED=0 go test ./server -run '^TestKeenloom(Disconnect|Checkpoints) amd64 с Go 1.26.4 для пакетов 64, 1300 и 2000 байт исходный клиент выделял 24 байта за цикл получения, копирования и возврата буфера. После прогрева пулов оба клиента показали 0 Б/операцию, ёмкости 256, 1536 и 2048 байт соответственно. У серверов в тесте с пакетом 1300 байт также 0 Б/операцию вместо 24. Создание новых массивов после очистки пула и другие этапы передачи в эти цифры не входят.

### Тестовая ветка

`branch-build.yml` обновляет предварительный релиз `branch-<slug>`. В нём публикуются пакеты и `branch-manifest.json`. Для проверки на роутере выберите ветку в [настройках обновления](docs/guide/quickstart.md#обслуживание).

Для проверки маршрута обновлений на роутере с ограниченным прямым доступом к GitHub выберите клиент Keenloom, проверьте стабильный канал и загрузите ядро из GitHub Release. Повторите со сторонним интерфейсом. После остановки выбранного туннеля повторная проверка должна вернуть ошибку подключения.

### Пакет

Перенесите записи из `[Unreleased]` в раздел `[X.Y.Z] — YYYY-MM-DD` файла [CHANGELOG.md](CHANGELOG.md). Оставьте пустой раздел `[Unreleased]` сверху. На проверенном коммите `main` создайте и отправьте тег `X.Y.Z` или `vX.Y.Z`. Workflow берёт описание из раздела версии.

### Протокольные ядра

1. В PR от `check-upstream.yml` проверьте `dry-run-build-cores`, изменения CLI и форматов ссылок. Бот меняет `revision`. Проверьте `version` и `minKeenloomVersion` в [манифесте](engines-specs/manifest.json) вручную. Если минимум не указан, `cores.yml` использует последний релизный тег пакета.
2. Запустите `bash scripts/build-cores.sh all` на Linux. Для каждой архитектуры проверьте через `tar -tzf` полный архив и варианты `-server.tar.gz` и `-client.tar.gz`. Клиент MRTT включает `mdtt-client`. Скрипт применяет патчи в порядке имён и запускает тесты `TestKeenloom` для буферов клиента и пакета `./server`. Проверьте сохранение привязок и счётчиков при остановке. После вывода `[СТАТ]` файл `server.log` не должен появляться или изменяться.
3. Подготовьте раздел `[cores-YYYYMMDD] — YYYY-MM-DD` в [журнале ядер](engines-specs/CHANGELOG.md) и оставьте пустой `[Unreleased]`. После слияния в `main` отправьте тег `cores-YYYYMMDD`.

Для настройки подписи выполните `go run ./cmd/sign-manifest -keygen`. Закрытый ключ храните в секрете GitHub Actions `CORES_ED25519_PRIVATE_KEY`, публичный задайте в `config.DefaultCoresPublicKey`. Без секрета workflow публикует неподписанный манифест.
 -bench KeenloomRouteKey -benchmem -count=3
```

В контрольном замере на Windows amd64 с Go 1.26.4 для пакетов 64, 1300 и 2000 байт исходный клиент выделял 24 байта за цикл получения, копирования и возврата буфера. После прогрева пулов оба клиента показали 0 Б/операцию, ёмкости 256, 1536 и 2048 байт соответственно. У серверов в тесте с пакетом 1300 байт также 0 Б/операцию вместо 24. Создание новых массивов после очистки пула и другие этапы передачи в эти цифры не входят.

### Тестовая ветка

`branch-build.yml` обновляет предварительный релиз `branch-<slug>`. В нём публикуются пакеты и `branch-manifest.json`. Для проверки на роутере выберите ветку в [настройках обновления](docs/guide/quickstart.md#обслуживание).

Для проверки маршрута обновлений на роутере с ограниченным прямым доступом к GitHub выберите клиент Keenloom, проверьте стабильный канал и загрузите ядро из GitHub Release. Повторите со сторонним интерфейсом. После остановки выбранного туннеля повторная проверка должна вернуть ошибку подключения.

### Пакет

Перенесите записи из `[Unreleased]` в раздел `[X.Y.Z] — YYYY-MM-DD` файла [CHANGELOG.md](CHANGELOG.md). Оставьте пустой раздел `[Unreleased]` сверху. На проверенном коммите `main` создайте и отправьте тег `X.Y.Z` или `vX.Y.Z`. Workflow берёт описание из раздела версии.

### Протокольные ядра

1. В PR от `check-upstream.yml` проверьте `dry-run-build-cores`, изменения CLI и форматов ссылок. Бот меняет `revision`. Проверьте `version` и `minKeenloomVersion` в [манифесте](engines-specs/manifest.json) вручную. Если минимум не указан, `cores.yml` использует последний релизный тег пакета.
2. Запустите `bash scripts/build-cores.sh all` на Linux. Для каждой архитектуры проверьте через `tar -tzf` полный архив и варианты `-server.tar.gz` и `-client.tar.gz`. Клиент MRTT включает `mdtt-client`. Скрипт применяет патчи в порядке имён и запускает тесты `TestKeenloom` для буферов клиента и пакета `./server`. Проверьте сохранение привязок и счётчиков при остановке. После вывода `[СТАТ]` файл `server.log` не должен появляться или изменяться.
3. Подготовьте раздел `[cores-YYYYMMDD] — YYYY-MM-DD` в [журнале ядер](engines-specs/CHANGELOG.md) и оставьте пустой `[Unreleased]`. После слияния в `main` отправьте тег `cores-YYYYMMDD`.

Для настройки подписи выполните `go run ./cmd/sign-manifest -keygen`. Закрытый ключ храните в секрете GitHub Actions `CORES_ED25519_PRIVATE_KEY`, публичный задайте в `config.DefaultCoresPublicKey`. Без секрета workflow публикует неподписанный манифест.
