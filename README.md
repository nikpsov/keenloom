<p align="center">
  <img src="docs/assets/banner.jpg" alt="keenloom — Tunnels, Hub & Modular Networking for KeeneticOS" width="100%" />
</p>

# Keenloom — VK TURN и сетевые туннели для Keenetic и Netcraze

**Keenloom** — веб-панель с открытым исходным кодом для управления туннелями на роутерах Keenetic и Netcraze. Работает на KeeneticOS 5.x и устанавливается через Entware.

## Возможности

- **Сервер VK TURN.** Подключайте смартфоны и другие роутеры к своему серверу по ссылке или QR-коду.
- **Клиент VK TURN.** Направляйте трафик выбранных устройств через внешний сервер.
- **Хаб.** Объединяйте сети нескольких роутеров и открывайте их панели управления из одного места.

Модуль VK TURN поддерживает **MRTT** и **qWDTT**. Для каждого протокола можно установить только сервер, только клиент или оба компонента. Обновления этих компонентов доступны отдельно от обновлений панели в [разделе обслуживания](docs/guide/quickstart.md#обслуживание).

## Установка

Убедитесь, что на роутере установлены KeeneticOS 5.x и Entware для `aarch64-3.10`, `mipsel-3.4` или `mips-3.4`. Выполните в SSH-сессии Entware следующие команды.

```sh
opkg update && opkg install ca-certificates wget-ssl
wget -qO- https://nikpsov.github.io/keenloom/install.sh | sh
```

Откройте `http://<IP-роутера>:7780` в домашней сети и войдите с учётной записью администратора роутера.

Чтобы настроить туннель, откройте **Настройки → Компоненты**, установите и включите **VK TURN**.

## Документация

Если после обновления узел потерял связь, см. [проверку маршрутов Хаба](docs/guide/troubleshooting.md#проверка-маршрутов-хаба).

Если роутер не сохранил изменения или прервал создание копии, откройте [руководство по устранению неполадок](docs/guide/troubleshooting.md).

[Как проверить статистику после отключения питания](docs/guide/troubleshooting.md#после-отключения-питания-пропала-часть-статистики-трафика)

[Сайт Keenloom](https://nikpsov.github.io/keenloom/) · [Настройка VK TURN](https://nikpsov.github.io/keenloom/quickstart/) · [Хаб](https://nikpsov.github.io/keenloom/hub/) · [Диагностика](https://nikpsov.github.io/keenloom/troubleshooting/)

| Задача | Руководство |
|---|---|
| Настроить сервер и выдать клиенту ссылку или QR-код | [Сервер на роутере](docs/guide/quickstart.md#сервер-на-роутере) |
| Направить трафик устройств через внешний сервер | [Клиент на роутере](docs/guide/quickstart.md#клиент-на-роутере) |
| Объединить сети или управлять удалённым роутером | [Хаб и узлы](docs/guide/hub.md) |
| Сохранить настройки, настроить обновления через туннель или удалить пакет | [Обслуживание](docs/guide/quickstart.md#обслуживание) |
| Обновить dev.18 или dev.19 без SSH при остановке на 89% | [Восстановление панели](docs/guide/troubleshooting.md#обновление-останавливается-на-89) |
| Проверить автозапуск туннеля, подключение и собрать логи | [Диагностика](docs/guide/troubleshooting.md) |

Для разработчиков — [сборка, тесты и архитектура](DEVELOPMENT.md), [каталог интерфейса Keenloom UI](docs/architecture/keenloom-ui.md) и [правила участия](CONTRIBUTING.md).

## Поддержка проекта

[Поддержать разработку через ЮMoney](https://yoomoney.ru/to/4100119711183057)

Помочь проекту можно и через [GitHub Issues](https://github.com/nikpsov/keenloom/issues). Предложите новую функцию или [сообщите об ошибке](docs/guide/troubleshooting.md#логи-и-обращение-в-поддержку).

## Лицензия

Проект распространяется под лицензией **GNU General Public License v3.0** — см. [LICENSE](LICENSE).
