# HTTP API и интерфейс Svelte

## Схема взаимодействия

```mermaid
flowchart LR
    SPA["Frontend SPA<br/>Svelte 5 + Runes<br/>(встроен как .gz)"] -- "REST JSON" --> MUX["api.Server<br/>RequireSession"]
    SSE["api.SSEHub"] -- "GET /api/events (SSE)" --> SPA
    MUX --> SYS["handlers_system.go<br/>+ diagnostics.go + sysmon"]
    MUX --> CMP["handlers_components.go"]
    MUX --> MOD["/api/modules/{id}/*<br/>(requireComponentActive)"]
```

## Карта REST API

### Публичные маршруты (без сессии)
- `GET /api/auth/status` (возвращает статус сессии + публичные поля `routerModel`, `routerShort`, `hostname`), `POST /api/auth/login`, `POST /api/auth/logout`

### Системные маршруты (`internal/api/server.go`, требуют сессию)
- **Отчёт о нагрузке:** защищённые маршруты `GET /api/system/recording` (состояние и до 10 последних точек), `GET /api/system/recording/report` (весь JSON), `POST /api/system/recording/{start,stop,clear}`. Ответы не кэшируются. Пока карточка не раскрыта, панель не запрашивает отчёт. Обновление ручное. Только во время записи для зарегистрированных процессов читается `/proc/<pid>/io`. В `processes` поле `writeBytes` суммирует прирост `write_bytes` между соседними замерами с одинаковым временем запуска процесса, `ioIntervals` считает такие интервалы. Ноль интервалов означает отсутствие данных. Счётчики `storage` относятся к самой панели.
- **Система и диагностика:** `GET /api/system/info`, `GET /api/system/resources`, `GET /api/system/logs`, `GET /api/system/diagnostics/logs`, `GET /api/system/external-host`, `GET /api/system/dns-info`, `GET /api/ndms/policies`, `POST /api/system/restart`
- **Настройки:** `GET /api/settings`, `PATCH /api/settings`
- **Обновления:** `GET /api/system/update`, `GET /api/system/update/connections`, `GET /api/system/update/branches`, `GET /api/system/update/changelog`, `POST /api/system/update/apply`
- **Бэкапы и снапшоты:** `GET /api/system/backups/sections`, `POST /api/system/backups/export`, `POST /api/system/backups/inspect`, `POST /api/system/backups/restore`, `GET /api/system/snapshots`, `GET /api/system/snapshots/{id}/download`, `DELETE /api/system/snapshots/{id}`
- **Компоненты и артефакты:** `GET /api/components`, `POST /api/components/refresh`, `POST /api/components/{id}/{install,uninstall,enable,disable}`, `POST /api/components/{id}/artifacts/{engine}/{install,upload}`, `DELETE /api/components/{id}/artifacts/{engine}`
- **События:** `GET /api/events` (SSE)

### Маршруты модуля `vk-turn` (`/api/modules/vk-turn/...`)
- **Аккаунты** — `GET /accounts`, `POST /accounts/import`, `PATCH|DELETE /accounts/{id}`, `POST /accounts/{id}/check`, `POST /accounts/vkteams/test`, `GET /extension/download`.
- **VK QR** — `POST /accounts/vk-qr/start`, `GET /accounts/vk-qr/{sid}`, `POST /accounts/vk-qr/{sid}/validate`.
- **Инстансы** — `POST /links/decode`, `GET /instances/suggest`, `GET|POST /instances`, `PATCH|DELETE /instances/{id}`, `POST /instances/{id}/{start,stop,restart}`, `GET /instances/{id}/logs`, `GET /servers/presence`.
- **Пользователи** — `POST /instances/{id}/users`, `PATCH|DELETE /instances/{id}/users/{uid}`, `POST /instances/{id}/users/{uid}/rotate-key`, `GET /instances/{id}/users/{uid}/link`.
- **Ядра** — `GET /cores`, `POST /cores/refresh`, `POST /cores/{engine}/{install,upload}`, `DELETE /cores/{engine}`. Установка и удаление через API модуля и через `/api/components/{id}/artifacts/{engine}` поддерживают `?role=server` и `?role=client`. Без параметра установка сохраняет текущие роли (обе при первой установке), удаление затрагивает весь движок. Мастер установки компонента принимает элементы `artifacts` вида `mrtt:server` или имя движка. В `CoreStatus.roles` доступны `role`, `installed`, `installedBytes` и при наличии отдельного архива `downloadBytes`. Поле `freeBytes` зависит от поддержки файловой системы.

### Маршруты модуля `hub` (`/api/modules/hub/...`)
Для VK TURN запрос `DELETE /api/modules/vk-turn/instances/{id}/logs` очищает журнал существующего экземпляра в tmpfs под блокировкой RingLog. LiveLogModal вызывает переданный clearLogs и перечитывает хвост, чтобы показать новые строки. Без обработчика очистка остаётся локальной.

- **Статус, логи и подбор:** `GET /status`, `GET /logs`, `GET /suggest`
- **Хаб и узлы:** `POST|PATCH|DELETE /hub`, `POST /hub/transport/{apply,cancel}` (двухфазная миграция WG/AWG и порта), `POST /hub/nodes`, `PATCH|DELETE /hub/nodes/{id}`, `POST /hub/nodes/{id}/approve-subnets`, `GET /hub/nodes/{id}/invite`
- **Узел (Spoke):** `POST /invite/decode`, `POST /spoke/connect`, `PATCH|DELETE /spoke`, `POST /spoke/toggle`, `POST /spoke/checkin`
- **Прокси управления** — `/nodes/{id}/proxy/{target}` и `/nodes/{id}/proxy/{target}/{rest...}` принимают запросы с сессией.

Поле `services` узла хранится на Хабе и передаётся в POST, PATCH и статусе. Элемент содержит `name`, `port` и необязательный IPv4 `ip`. PATCH без списка сохраняет ссылки, пустой массив очищает. В приглашение и обмен между узлами список не входит. В HubNodeModal вкладки «Общее» и «Ссылки» используют общую форму. При сохранении ссылок без других изменений клиент отправляет только services. UpdateNode через Store.Update сравнивает значения до и после PATCH. Изменения только списка ссылок не вызывают applyHubRuntime, в том числе если клиент повторно прислал прежние параметры сети. При переименовании узла применение нужно для обновления описания пира.

В `features/hub/services.ts` пустой IP означает `tunnelIp`. Для устройств доступны профили `hub_to_spoke` и `bidirectional`. Исходную сеть определяет единственный ключ `subnetNames` для `virtualSourceBridge`. При равных масках сохраняется смещение устройства в сети. Остальные адреса требуют попадания в `approvedSubnets`. Неоднозначное виртуальное сопоставление блокирует переход к устройствам. Браузер открывает HTTP-ссылки напрямую при тех же условиях, что и штатные кнопки узла.

Отдельный Control API внутри туннеля хаба использует TLS с проверкой SPKI. Маршруты `POST /hub/checkin` и `POST /hub/goodbye` не имеют префикса `/api/modules/hub`.

### Маршруты модуля `routing` (`/api/modules/routing/...`)
- **Состояние и настройки:** `GET /state` (статус, конфиг, пресеты, снимок устройств/политик/сегментов/интерфейсов Keenetic), `POST /toggle`, `PATCH /settings`, `POST /lists/refresh`, `GET /geodata/tags`, `POST /geodata/refresh`, `POST /geodata/upload`, `POST /probe`, `POST /diagnose`, `GET /connections/live`, `GET|DELETE /logs`.
- **Подключения, подписки и группы:** `POST /connections/parse`, `POST /connections`, `PATCH|DELETE /connections/{id}` (`?dryRun=1` возвращает зависимые правила/группы), `POST /subscriptions`, `PATCH|DELETE /subscriptions/{id}`, `POST /subscriptions/{id}/{refresh,select}`, `POST /groups`, `PATCH|DELETE /groups/{id}`.
- **Единый список правил:** `POST /rules`, `PATCH|DELETE /rules/{id}`, `POST /rules/reorder`. Сохранение применяет конфиг с предварительной проверкой `sing-box check` и авто-откатом при ошибке; переключение сервера в ручной подписке выполняется мгновенно через loopback Clash API. Потоковый парсер `.dat` нарезает только используемые теги и сразу удаляет временный `.dat`.
- **Интеграция с платформой:** провайдер `routing.UpdateProxyProvider` (`klroute`) регистрируется в `internal/updateproxy` для загрузки обновлений через локальный прокси маршрутизации; секция `backup.SectionRouting` сохраняет `/opt/etc/keenloom/modules/routing/config.json`.
- **Экран панели:** `frontend/src/routes/routing/+page.svelte` + `lib/features/routing/` (`RuleFormModal`, `ConnectionFormModal`, `SubscriptionFormModal`, `GroupFormModal`, `LiveConnectionsModal`, `helpers.ts`) с 3 вкладками («Правила», «Подключения», «Настройки» с диагностикой «Проверить сайт»). В `ComponentsTab` для компонента `routing` мастер установки автоматически предвыбирает `sing-box-lite` при `memTotalMB < 200` и `sing-box` при `>= 200`.

## Страницы и состояние

В списках VK TURN и Хаба раскладку определяет ширина содержимого `.kl-container` после вычета боковой панели и полей. Именованный CSS-контейнер `panel` переключает строки в компактный режим ниже 1060 px. Порог рассчитан по самой широкой сетке узлов. В браузерах без поддержки контейнеров используется компактный режим. В списках клиентов, серверов и пользователей оба представления MoreMenu получают один snippet действий на объект. Состояния загрузки и пустого списка клиентов и серверов оформляет ListState.

Для задач по интерфейсу см. [Keenloom UI v1](keenloom-ui.md). Общие композиции формы находятся в `frontend/src/lib/components/patterns/`. FormField отвечает за подпись и подсказку, FormSection — за секцию с необязательным действием. HubFormModal и ClientFormModal передают контролы через snippets и управляют их состоянием.

`GET /api/system/update/connections` сначала возвращает клиентские выходы из реестра, затем интерфейсы с описанием Keenloom (`ndms.IsOwnedDescription`), затем группы внешних поставщиков прокси и остальные поднятые WAN и VPN из NDMS и активные интерфейсы point-to-point без дубликатов. Элементы содержат `id`, `group`, `label` и `available`. Клиент группирует их без знания поставщиков. Для `proxy:` и `provider:` поле DNS скрывается и очищается при сохранении. Флаг UP не гарантирует доступ к GitHub. `PATCH /api/settings` сохраняет выбранный `updateConnection` и адрес `updateDns`. Карточка подключения на вкладке «Обновления» общая для программы и ядер компонентов. Как на вкладке «Общие», с `lg` карточки идут в две колонки. Сначала отображается обновление программы, затем подключение. При выборе системного подключения форма отправляет пустые строки в обоих полях, чтобы сбросить скрытый DNS. При исчезновении подключения его идентификатор остаётся видим в селекторе как недоступный.

| Файл / директория | Ответственность |
|---|---|
| `frontend/src/routes/+layout.svelte` + `lib/components/layout/` | Тонкая оболочка + `LoginScreen`, `Topbar`, `Sidebar`, `ToastHost`, `PageHeader`, глобальный `ConfirmDialog` |
| `frontend/src/routes/+page.svelte` | «Обзор системы»: карточки роутера, активные выходы, сводка модулей |
| `frontend/src/routes/settings/+page.svelte` + `lib/features/settings/` | 6 вкладок (`GeneralTab`, `ComponentsTab`, `UpdatesTab`, `BackupsTab`, `AccessTab`, `SystemTab`) + `ChangelogModal` (`changelog.ts`), `CoresModal` (удаление ядра и отдельных ролей через соответствующие `MoreMenu` с подтверждением), `BackupExportModal`, `BackupRestoreModal` и общий `LiveLogModal` |
| `frontend/src/routes/hub/+page.svelte` + `lib/features/hub/` | Выбор роли, карточки Хаба и Узла. Компоненты `HubFormModal`, `HubNodeModal`, `SpokeFormModal`, `InviteModal`, `SubnetList`, `RemoteAdminLinks`, `asc.ts` и общий `LiveLogModal` |
| `frontend/src/routes/vk-turn/*/+page.svelte` + `lib/features/vkturn/` | Формы `ServerFormModal`, `ServerUserModal`, `ClientFormModal`, а также `UserLinkModal`, `VkQrModal`, `AccountImportModal`, `helpers.ts` и общий `LiveLogModal` |
| `frontend/src/app.css` + `frontend/src/styles/` | Модульные стили (`tokens.css` с `@theme inline`, `base.css`, `forms.css`, `components.css`), светлая/тёмная темы и мобильные медиа-запросы |

- Меню VK TURN ведёт на `/vk-turn`. После загрузки инстансов страница выбирает вкладку и заменяет запись истории. Вложенные маршруты открываются напрямую. В `localStorage` сохраняются явный выбор вкладки и идентификаторы раскрытых списков. Идентификаторы удалённых серверов удаляются после загрузки списка.
- Каждая группа `.kl-tablist` ограничивает область CSS-якоря активной вкладки, чтобы модалка и страница не влияли друг на друга. Без поддержки области якоря используется подчёркивание самой вкладки.
- Затемнение краёв `.kl-tablist` зависит от прокрутки самой группы. В начале левый край открыт, в конце открыт правый, без переполнения открыты оба. Для `scroll(self inline)` сохраняйте явное `animation-duration: auto` и проверяйте минифицированную сборку.
- Для разработчиков предусмотрен один общий сеанс `sysmon.Recorder` на службу. При старте снимается база счётчиков, затем раз в минуту читаются PID панели и зарегистрированных процессов без обхода дерева. Разница CPU независима от интерактивных замеров. История содержит до 1440 точек (45 КиБ для массива на amd64), время Unix в секундах, CPU в процентах, RSS, доступная память и объекты Go в МиБ. Средние и максимумы относятся к замерам, сгруппированным по PID и роли. Для CPU нужны два чтения. После 64 сочетаний новые строки не добавляются, `truncated` сигнализирует об этом. Суммы продолжают учитывать все зарегистрированные процессы.
- Таймер и учёт записей отключаются при остановке, через сутки или при закрытии сервера. До первого запуска и после очистки буфера нет. Остановленный отчёт остаётся в RAM до очистки или перезапуска, повторный старт без очистки и очистка во время сбора возвращают 409. В отчёт не включаются имена, настройки, пути и логи. Метрики Go относятся к панели, число и процессорное время циклов GC накоплены с её запуска.
- Без слушателей `SSEHub.Publish` пропускает сериализацию. Доставка в подключённые браузеры остаётся неблокирующей. `createVisibleRefresh` объединяет фоновые события для сводок компонентов, системы, Хаба и VK TURN за 250 мс. Скрытая вкладка откладывает эти запросы и автоматическую проверку обновлений до возврата. События во время чтения ставят в очередь ещё одно обновление. Прямые действия, обработка локального статуса туннеля и вход по QR-коду сохраняют свой порядок.
- Для обычных замеров `sysmon` и `presence` собирают данные по запросу открытой страницы. `Sampler` объединяет запросы за одну секунду при совпадении списка процессов. Первый замер, изменение списка, перерыв свыше 15 с или истечение 30 с с последнего обхода запускают поиск потомков в `/proc`. Промежуточные замеры перечитывают известные PID и проверяют родительские связи.
- Сборка SPA описана в [руководстве разработчика](../../DEVELOPMENT.md).

### Служебные подключения и расписание маршрутизации

Локальный mixed-in (127.0.0.1:17890) выделен обновлениям. Приоритет у updateViaConnectionId, затем у первого VPN-правила, если явного выбора нет. При пропаже выбранного выхода запрос отклоняется. Проверка внешнего IP использует отдельный probe-in (127.0.0.1:17891) с выбором маршрута по auth_user. Для резервирования используется urltest с mode=failover. Загрузка списков идёт вне opMu, применение берёт текущую конфигурацию под блокировкой. Планировщик проверяет сроки раз в минуту. Интервал подписки 0 наследует общий autoRefreshHours, общий 0 отключает обновления по умолчанию.

Внешние .srs разбирает установленное ядро через rule-set decompile. Компилятор и диагностика используют общий индекс. Домены и IPv4 разделены, подсети передаются в ipset. Статические наборы от 4 КиБ компилируются в .srs в tmpfs, scope остаётся в JSON. При прежней конфигурации ядра достаточно замены файлов и изменившегося плана фаервола.

Вкладки маршрутизации используют единое меню действий страницы. Выбор выхода нового правила явный. Черновик настроек переживает переключение вкладок и обновления routing.state до отмены или сохранения. Интервал 0 передаётся явно.

GET /api/modules/routing/requests открывает SSE-поток на основе локального Clash /logs. Панель закрывает подписку при паузе, скрытии вкладки или закрытии окна. Лимит передачи 40 событий в секунду, хранение только в браузере.

Режим urltest настроен на проверку 64 КиБ с интервалом 15 минут. Failover использует короткий запрос раз в минуту.
