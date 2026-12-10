# simple

Пакет `git.overspace/proxy/simple` создаёт прокси-сервер с одним маршрутом для
обычных HTTP-запросов и CONNECT. Вызовите `Proxy(cfg, logger)` и передайте
слушатели по [контракту сервера](../README.md#обслуживание-и-остановка).

`simple.Config` — псевдоним [config.SimpleConfig](./config/README.md) с
настройками вышестоящего прокси и таймаутов. Правила обработки и подключение
к собственному HTTP-серверу описаны в [simple/handler](./handler/README.md),
функции работы с адресами — в [simple/utils](./utils/README.md).
