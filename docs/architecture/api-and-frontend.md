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
- **Настройки:** `GET /api/settings`, `PATCH /api/settings`, `GET /api/system/keendns-cloud`, `PUT /api/system/keendns-cloud`
- **Обновления:** `GET /api/system/update`, `GET /api/system/update/connections`, `GET /api/system/update/route-status`, `GET /api/system/update/branches`, `GET /api/system/update/changelog`, `POST /api/system/update/apply`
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
- **Хаб и узлы:** `POST|PATCH|DELETE /hub`, `POST /hub/transport/{apply,cancel}` (двухфазная миграция WG/AWG и порта; при отсутствии управляемых узлов применяется сразу), `POST /hub/nodes`, `PATCH|DELETE /hub/nodes/{id}`, `POST /hub/nodes/{id}/approve-subnets`, `GET /hub/nodes/{id}/invite`, `GET /hub/nodes/{id}/wg-config` (генерация `.conf`, PNG QR-кода конфига и ссылок на портал), `POST /hub/nodes/{id}/rotate-key` (перевыпуск ключа для `device`)
- **Узел (Spoke):** `POST /invite/decode`, `POST /spoke/connect`, `PATCH|DELETE /spoke`, `POST /spoke/toggle`, `POST /spoke/checkin`
- **Прокси управления** — `/nodes/{id}/proxy/{target}` и `/nodes/{id}/proxy/{target}/{rest...}` принимают запросы с сессией.

`HubNode.Kind` поддерживает две роли: `keenloom` (по умолчанию, управляемый узел с `check-in`) и `device` (телефон/ПК без собственной LAN, с `ClientScope`: `internet_only` | `hub_lan` | `all_hub` | `internet`, опциональным `ClientDNS`, флагами `PortalAccess` и `PortalAdminLinks`). Для `device` фаервол Хаба (`HubFirewallRule.ClientPeers`) добавляет адресные правила `FORWARD` и `MASQUERADE` от `TunnelIP/32` (в режиме `internet_only` блокирует доступ к LAN/частным сетям и INPUT кроме DNS `:53`). Read-only портал `GET /api/portal/hub/data` монтируется через `PublicAPIMounter` и пускает администратора либо активное устройство `device` (кроме `internet_only`) строго по TCP `RemoteAddr == TunnelIP`; `HubConfig.PortalHost` (по умолчанию `hub.keenloom.net`) регистрируется в KeeneticOS через `ip host` на зарезервированный IP портала `.254` с `iptables PREROUTING REDIRECT` порта 80 на `ListenPort`. На фронтенде `/hub` и `/portal` используют общий компонент `HubWorkspace.svelte`, а `+layout.svelte` автоматически перенаправляет авторизованные по WG устройства с `/` на `/portal`.

Поле `services` хранится на Хабе (для узлов и для самого Хаба в `HubConfig.Services`) и передаётся в POST, PATCH, статусе и в `check-in` (`CheckinResponse.HubServices` для профиля `bidirectional` и `RemotePeerInfo.Services` для `AllowSpokeToSpoke`). Элемент содержит `name`, `port`, необязательные IPv4 `ip` и `icon` (из набора `allowedServiceIcons`; «Ссылка» нормализуется в пустую строку). Непустой `target` (одна строка до 2048 байт) обнуляет порт и IP. Хаб хранит его как текст. Панель открывает только http(s), ssh, sftp, rdp и vnc с хостом без пароля, для копирования доступны команды с аргументами. Локальные пути не поддерживаются. Подстановка виртуального IP для target отключена. Для Хаба и узлов поддерживается необязательное поле `modelOverride` (пользовательское название модели роутера, приоритетнее `displayModel` и `model`). PATCH без списка `services` сохраняет ссылки, пустой массив очищает. В приглашение список не входит. В `HubFormModal` (с поддержкой `initialTab`, `addLinkOnOpen`, `editServiceIndex`) и `HubNodeModal` (с `editServiceIndex`) редактирование ссылок вынесено в общий компонент `HubServicesEditor`. UpdateNode через Store.Update сравнивает значения до и после PATCH: изменения только `services` или `modelOverride` не вызывают `applyHubRuntime`. При переименовании узла применение нужно для обновления описания пира.

Хаб ведёт 24-часовую историю доступности узлов в памяти (`Manager.uptime`, 24 почасовых слота) через фоновый опрос раз в минуту (`sampleHubUptime`), входящие `check-in` и `goodbye`, отдавая её в `MinutesUp` и `ObservedMin` (`NodeRuntimeView` и `RemotePeerInfo`) без записи на flash. На стороне узла (Spoke) история доступности соседей хранится только в оперативной памяти (`Manager.peerUptime`) и не записывается в `config.json`. При удалении узла или сбросе Хаба состояние очищается. В `check-in` также синхронизируются `DisplayModel`, `HubKeenloomVer`, `HubModelOverride`, `VirtualSourceCIDR` и читаемые названия LAN-сегментов (`subnetLabel`); `equalRemotePeers` учитывает все эти поля при обновлении списка соседей.

В `features/hub/services.ts` пустой IP означает `tunnelIp`. Для устройств доступны профили `hub_to_spoke` и `bidirectional`. Исходную сеть определяет единственный ключ `subnetNames` для `virtualSourceBridge`. При равных масках сохраняется смещение устройства в сети. Остальные адреса требуют попадания в `approvedSubnets`. Неоднозначное виртуальное сопоставление блокирует переход к устройствам. Браузер открывает HTTP-ссылки напрямую при тех же условиях, что и штатные кнопки узла.

Отдельный Control API внутри туннеля хаба использует TLS с проверкой SPKI. Маршруты `POST /hub/checkin` и `POST /hub/goodbye` не имеют префикса `/api/modules/hub`.

## Страницы и состояние

При прямом открытии `/portal` корневой layout пропускает `app.bootstrap()`. Обе ссылки входа из `HubWorkspace` открывают `/?admin=1` с `data-sveltekit-reload`, чтобы заново смонтировать layout и проверить сессию без автоматического возврата на портал.

`CoreStatus.wanBinding` содержит `supported` и `minimum`. Форма VK TURN разрешает выбор конкретного выхода только при `supported=true`. Если ранее выбранный выход больше не поддерживается, доступен возврат к системному маршруту. До явного сброса или установки подходящего клиента отправка формы заблокирована.

**Изолированные макеты.** [Инструмент макетирования](../../frontend/tools/mockup/README.md) копирует исходники во временный каталог, подключает Svelte-компонент версии из `scratch` и использует общие стили, Topbar, Sidebar и PageHeader. Данные и сценарии принадлежат конкретной версии. Рабочая панель не импортирует файлы из `scratch`. В обычной сверке подменяется страница временной копии. В режиме `--integrated` сохраняется код маршрута, ответы API подменяются локальными данными. Проверяется только область выбранного селектора.

В списках VK TURN и Хаба раскладку определяет ширина содержимого `.kl-container` после вычета боковой панели и полей. Именованный CSS-контейнер `panel` переключает строки в компактный режим ниже 1060 px. Порог рассчитан по самой широкой сетке узлов. В браузерах без поддержки контейнеров используется компактный режим. В списках клиентов, серверов и пользователей оба представления MoreMenu получают один snippet действий на объект. Состояния загрузки и пустого списка клиентов и серверов оформляет ListState.

Для задач по интерфейсу см. [Keenloom UI v1](keenloom-ui.md). Общие композиции формы находятся в `frontend/src/lib/components/patterns/`. FormField отвечает за подпись и подсказку, FormSection — за секцию с необязательным действием. HubFormModal и ClientFormModal передают контролы через snippets и управляют их состоянием.

В пределах страницы настроек NetworkTab сохраняет данные и черновики между вкладками. Один раз при входе в настройки загружает KeenDNS, подключения и статус маршрута. До первого ответа KeenDNS занимает место карточки, смена вкладок не запускает запросы. Оба списка используют для `exit:` описание клиента из `ndms.Desc` и имя интерфейса Linux в скобках.

`GET /api/system/update/connections` сначала возвращает клиентские выходы из реестра, затем интерфейсы с описанием Keenloom (`ndms.IsOwnedDescription`), затем группы внешних поставщиков прокси и остальные поднятые WAN и VPN из NDMS и активные интерфейсы point-to-point без дубликатов. Элементы содержат `id`, `group`, `label` и `available`. Клиент группирует их без знания поставщиков. Для `proxy:` и `provider:` поле DNS скрывается и очищается при сохранении. Флаг UP не гарантирует доступ к GitHub. `PATCH /api/settings` сохраняет `updateMode` (`off` / `auto` / `always`, с обратной совместимостью через `EffectiveUpdateMode`), выбранный `updateConnection`, адрес `updateDns` и флаг `updateFallbackOnly`, сбрасывая кэш маршрута в `UpdateRouteTracker`. `GET /api/system/update/route-status` возвращает фактический последний маршрут обновлений (`direct` / `tunnel` / `proxy`). Карточки «KeenDNS через туннель» и «Подключение для обновлений» вынесены на отдельную вкладку «Настройки → Сеть» (`NetworkTab`, с `lg` в две колонки) в едином формате (режим работы + выбор подключения, который остаётся видимым и неактивным при режиме «Напрямую», сохраняя выбранный туннель); на вкладке «Обновления» показана краткая сводка активного подключения со ссылкой перехода в «Сеть». Карточка KeenDNS отображается только если роутер поддерживает облачные компоненты (`ndw.components` содержит `ndns` или `cloudcontrol` в `/show/version`, с фолбэком на `/show/ndns` и `/show/cloud`). При исчезновении подключения его идентификатор остаётся видим в селекторе как недоступный.

| Файл / директория | Ответственность |
|---|---|
| `frontend/src/routes/+layout.svelte` + `lib/components/layout/` | Тонкая оболочка + `LoginScreen`, `Topbar`, `Sidebar`, `ToastHost`, `PageHeader`, глобальный `ConfirmDialog` |
| `frontend/src/routes/+page.svelte` | «Обзор системы»: карточки роутера, активные выходы, сводка модулей |
| `frontend/src/routes/settings/+page.svelte` + `lib/features/settings/` | 7 вкладок (`GeneralTab`, `NetworkTab`, `ComponentsTab`, `UpdatesTab`, `BackupsTab`, `AccessTab`, `SystemTab`) + `ChangelogModal` (`changelog.ts`), `CoresModal` (удаление ядра и отдельных ролей через соответствующие `MoreMenu` с подтверждением), `BackupExportModal`, `BackupRestoreModal` и общий `LiveLogModal` |
| `frontend/src/routes/hub/+page.svelte`, `routes/portal/+page.svelte` + `lib/features/hub/` | Выбор роли и 3-вкладочное рабочее пространство Хаба (`HubWorkspace.svelte`: «Моя сеть», «Ссылки», «Управление») для ролей Хаб, Узел и read-only PWA-портала `/portal` (`static/portal.webmanifest`). Компоненты `HubFormModal`, `HubNodeModal`, `HubServicesEditor`, `SpokeFormModal`, `InviteModal`, `WGConfigModal`, `ServiceIcon`, `Uptime`, `icons.ts`, `services.ts`, `asc.ts` и общий `LiveLogModal` |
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

## Управление подключениями и справкой

Обработчики запуска и остановки VK TURN вызывают SetEnabled. Неизвестный идентификатор возвращает 404. При ошибке сохранения флага ответ сообщает текущее состояние и последствия перезагрузки. Перед удалением аккаунта панель перечисляет связанные подключения из загруженного списка.

Для полей VK TURN, описанных в `features/vkturn/choices.ts`, список и подсказка строятся из одного набора значений. Транспортные значения для API сохраняются при изменении подписей.

## Перезапуск и диагностика VK TURN

Кнопка «Перезапустить» доступна при установленном ядре и включённом подключении. Запрос перезапуска выключенного подключения возвращает HTTP 400 без запуска процесса. Флаг меняет переключатель в списке. «Постоянный» и «Авто (при ограничениях)» задают поведение включённого клиента.

В отчёте `enabled` и `mode` описывают сохранённые настройки, `state` — текущее состояние, `retry` — ожидание повтора после ошибки запуска. В поле `autostart` остаётся результат первого решения модуля. Значения `started`, `failed`, `skipped-disabled`, `managed-auto` и `not-evaluated` означают запуск процесса, ошибку, пропуск выключенного подключения, передачу управления резервированию и отсутствие решения для нового подключения. Успешный запуск процесса ещё не подтверждает связь.

## Сетевой снимок

«Скачать диагностику» на вкладке «Система» использует существующий GET `/api/system/diagnostics/logs`. При экспорте обработчик читает состояние интерфейсов, сводку общих сетевых служб и диагностические строки модулей. К счётчикам маршрутов добавляются до 16 строк расхождений на план и число пропущенных строк `omitted`. Сети и интерфейсы обозначаются `net-N/длина` и `if-N` в пределах выгрузки. В известных форматах журналов маскируются логины, имена Хаба и узлов и идентификаторы сеансов. Журналы проходят маскировку ключей WireGuard, заголовков авторизации, паролей и ссылок подключения. Внутри одного отчёта одинаковые IPv4 в журналах получают один псевдоним, после 256 уникальных адресов используется общая метка. Произвольный текст журнала может содержать персональные данные.

## Подтверждение установки Keenloom

После проверки пакета POST `/api/system/update/apply` возвращает `attempt`, метку запуска службы `started`, ожидаемые версию и коммит, а также `route` последнего перехода при загрузке IPK. Ответ подтверждает передачу установщику. В течение двух минут панель опрашивает `GET /api/system/info?update=1` без кэширования и без обращения к NDMS. Поле `install` содержит идентификатор попытки, состояние и код выхода. Для текущей попытки `failed` и `log-error` прерывают ожидание.

Для подтверждения нужны `installed`, новая метка запуска, целевая версия и совпадение коммита, если он задан. При откате на старую панель без этих полей проверяется смена версии на целевую. Потеря связи и ответ 401 сами по себе установку не подтверждают. Вкладка «Сеть» показывает последний запрос всех обновлений, а вкладка «Обновления» отдельно сообщает маршрут загрузки пакета.
