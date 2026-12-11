# selective

Пакет `git.overspace/proxy/selective` создаёт прокси-сервер с выбором маршрута
по хосту назначения. Вызовите `New(cfg, logger)` и передайте
слушатели по [контракту сервера](../README.md#обслуживание-и-остановка).

`selective.Config` — псевдоним [config.SelectiveConfig](./config/README.md) с
правилами и таймаутами. Синтаксис и приоритет правил описаны в
[selective/selector](./selector/README.md), результат выбора — в
[selective/rules](./rules/README.md). Подключение к своему HTTP-серверу описано в
[selective/handler](./handler/README.md), функции работы с адресами — в
[selective/utils](./utils/README.md).

`New` использует штатный селектор. Если нужен собственный селектор,
передайте его в `handler.New`. Параметр `options` у `selective.New` пока
не применяется.
