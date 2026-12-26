# Аутентификация, хранилище аккаунтов и TURN-брокер

## Вход в панель

- `keenloom` не хранит собственные пароли администратора — логин и пароль проверяются напрямую через `/auth` роутера Keenetic.
- `KeeneticClient` определяет IP интерфейса `br0` и HTTP-порт веб-интерфейса (по умолчанию `80`), использует `directRouterTransport()` (`Proxy: nil`), чтобы учётные данные никогда не уходили через системный прокси.
- Клиент выбирает схему по ответу `/auth`. Если доступны обе, он сначала пробует `x-ndw2`. При отказе переходит к `x-ndw4-interactive` (Argon2id и HMAC-SHA3-512).
- `RouterLimiter` ограничивает повторные попытки. Поле `retryAfter` задаёт время ожидания.
- Защищённые маршруты проходят через `auth.RequireSession`. Для ограниченных публичных read-only маршрутов (например, `/api/portal/hub/data`) проверка сессии администратора выполняется хелпером `auth.IsAdminRequest`. Регистрация маршрутов описана в [карте API](api-and-frontend.md).

## Хранилище аккаунтов

В `internal/modules/vkturn/module.go` модуль передаёт в `accounts.NewVault` два пути относительно `/opt/etc/keenloom/modules/vk-turn/`.

| Путь | Содержимое |
|---|---|
| `vault.key` | 32 случайных байта в base64, права `0600` |
| `accounts/index.json` | Метаданные аккаунтов, которые возвращает `List` |
| `accounts/<id>.enc` | Секрет аккаунта, зашифрованный AES-256-GCM |

`internal/accounts/vault.go` записывает 12 байт nonce, шифротекст и 16 байт тега. AAD `keenloom-account-v1:<id>` связывает файл с аккаунтом. Для восстановления нужны и файлы аккаунтов, и соответствующий ключ. Записи на flash проходят через `config.WriteFileAtomic`.

## Получение параметров TURN

1. **VK Teams (`AuthVKTeams`, sentinel `__vkteams__`)** — гостевой звонок без аккаунта.
2. **VK (`transport="vk"`)** — обмен `remixsid` на `web_token` (с автообновлением при `ErrAccountExpired`), получение `callToken` и параметров TURN на `calls.okcdn.ru`. VK Creator создаёт `vkHash`.
3. **MAX (`transport="max"`)** — бинарный WebSocket к `api.oneme.ru` с адаптивной декомпрессией LZ4 и ротацией токена обратно в `Vault`.

`Broker.AcquireForAccount` кэширует результат в памяти и переиспользует его, пока до `ExpiresAt` остаётся больше 20 секунд (если не передан `bypassCache=true`).

Декодер MAX ограничивает размер буфера LZ4. Внешний ввод проверяет `FuzzDecodeMAXAppBody`.
