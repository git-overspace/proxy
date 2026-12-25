# Обработчики HTTP-прокси

Модуль предоставляет простой и селективный обработчики HTTP-прокси.

- [`simple`](./simple/README.md) — прямое подключение или работа через один вышестоящий прокси.
- [`selective`](./selective/README.md) — маршрутизация по доменным суффиксам и IP-подсетям.
- [`handlers/forward`](./handlers/forward/README.md) — пересылка HTTP-запросов и WebSocket Upgrade.
- [`handlers/tunnel`](./handlers/tunnel/README.md) — TCP-туннели через HTTP CONNECT.
- [`utils`](./utils/README.md) — проверка и нормализация адресов прокси.

Проверка из корня модуля: `go test ./...`.
