# keenloom

Менеджер TURN-туннелей (клиент и сервер **MRTT 1.5** и **qWDTT / WDTT**) для роутеров **Keenetic / Netcraze** под **Entware** (KeeneticOS 5.x).

## Возможности

- **Клиент и сервер на роутере:** создание собственного хоста (`MRTT` / `qWDTT`) и подключение как клиента через штатные интерфейсы `OpkgTun` в политиках Keenetic.
- **Аккаунты VK и MAX:** защищённое хранилище (AES-256-GCM), серверная TURN-привязка (токены не передаются клиентам), локальный TURN Broker (без капчи) и Chrome MV3 расширение для входа в 1 клик.
- **Авторизация через роутер:** вход в Web UI строго по учётной записи администратора Keenetic (`x-ndw2` и `x-ndw4-interactive`).
- **Безопасная совместная работа:** динамический выбор свободных `OpkgTun`, изолированные правила `netfilter.d`, минимальная нагрузка на RAM и флеш (логи и сокеты в `tmpfs`).
- **Независимое обновление ядер:** бинарники протоколов обновляются из Web UI по подписанному манифесту без переустановки `.ipk`.

## Требования

- Роутер **Keenetic** или **Netcraze** с прошивкой **KeeneticOS 5.x**.
- Установленный **Entware** (`aarch64-3.10`, `mipsel-3.4` или `mips-3.4`).

## Установка

Подключитесь к роутеру по SSH (Entware) и выполните:

```sh
wget -qO- https://nikpsov.github.io/keenloom/install.sh | sh
```

После установки Web UI будет доступен по адресу `http://<IP-роутера>:7780` (вход по логину и паролю администратора Keenetic).

## Обновление и удаление

Обновление доступно прямо из Web UI (**Настройки → Обновление keenloom**) либо через `opkg`:

```sh
opkg update && opkg upgrade keenloom
```

Ручная установка локального `.ipk` (например, для тестирования сборки):

```sh
opkg install --force-reinstall ./keenloom_0.1.0_<arch>.ipk
```

Удаление пакета (пользовательские конфиги в `/opt/etc/keenloom` и скачанные ядра в `/opt/lib/keenloom` сохраняются, системные правила и `OpkgTun` очищаются автоматически):

```sh
opkg remove keenloom
```

Полное удаление (вместе со всеми настройками, ключами, скачанными ядрами и фидом `opkg`):

```sh
opkg remove keenloom && rm -rf /opt/etc/keenloom /opt/lib/keenloom /opt/etc/opkg/keenloom.conf
```

Управление сервисом:

```sh
/opt/etc/init.d/S99keenloom start|stop|restart|status
```

## Документация для разработчиков

- Архитектура, сборка, тесты и обновления ядер: [DEVELOPMENT.md](DEVELOPMENT.md)
- Правила участия и оформления PR: [CONTRIBUTING.md](CONTRIBUTING.md)

## Лицензия

Проект распространяется под лицензией **GNU General Public License v3.0** — см. [LICENSE](LICENSE).
