# Библиотека компонентов HTTP-прокси

Модуль `git.overspace/proxy` предоставляет компоненты для построения HTTP-прокси серверов. Готовые обработчики можно подключить к собственному HTTP-серверу.

- [`simple`](./simple/README.md) — прямое подключение или работа через один вышестоящий прокси.
- [`selective`](./selective/README.md) — маршрутизация по доменным суффиксам и IP-подсетям.
- [`handlers/forward`](./handlers/forward/README.md) — пересылка HTTP-запросов и WebSocket Upgrade.
- [`handlers/tunnel`](./handlers/tunnel/README.md) — TCP-туннели через HTTP CONNECT.
- [`utils`](./utils/README.md) — проверка и нормализация адресов прокси.

[OverProxy](./cmd/README.md) — рабочее приложение-пример селективного HTTP-прокси. В [`internal`](./internal/README.md) показано, как связать компоненты библиотеки с HTTP-сервером и конфигурацией приложения. Для использования библиотеки эти пакеты не нужны.

Проверка из корня модуля: `go test ./...`.
