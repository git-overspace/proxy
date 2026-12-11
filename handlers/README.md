# handlers

Пакет `git.overspace/proxy/handlers` предоставляет псевдонимы типов конфигурации:
`Config` для `config.HandlerConfig` и `TimeoutConfig` для `config.TimeoutConfig`.
Поля и их значения описаны в [handlers/config](./config/README.md).

Чтобы задать таймаут в литерале `handlers.Config`, заполните вложенное поле
`TimeoutConfig`:

```go
cfg := handlers.Config{
    TimeoutConfig: handlers.TimeoutConfig{DialTimeout: 5 * time.Second},
}
```

Для HTTP-пересылки и CONNECT используются отдельные обработчики
[forward](./forward/README.md) и [tunnel](./tunnel/README.md).
