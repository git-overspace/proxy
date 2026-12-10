# selective

Пакет `git.overspace/proxy/selective` создаёт прокси-сервер с выбором маршрута
по хосту назначения. Вызовите `New(cfg, logger, options...)` и передайте
слушатели по [контракту сервера](../README.md#обслуживание-и-остановка).

`selective.Config` — псевдоним [config.SelectiveConfig](./config/README.md) с
правилами и таймаутами. Синтаксис и приоритет правил описаны в
[selective/selector](./selector/README.md), результат выбора — в
[selective/rules](./rules/README.md). Подключение к своему HTTP-серверу описано в
[selective/handler](./handler/README.md), функции работы с адресами — в
[selective/utils](./utils/README.md).

`WithSelector(factory)` задаёт фабрику для создаваемого сервера. Если фабрика
не задана или равна `nil`, используется `selector.New`.

## Пример правил

Сервер отвечает `403` для `example.test` и его поддоменов, а для остальных
разрешённых к маршрутизации назначений — `451`.

```go
cfg := selective.Config{
    Rules: map[string]string{
        "*":            "HTTP/451",
        "example.test": "HTTP/403",
    },
}
srv, err := selective.New(cfg, nil)
```
