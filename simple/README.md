# simple

`New(cfg, logger)` принимает `*Config` или объект, чей метод `ProxyConfig() *Config` возвращает конфигурацию. Если указан `ProxyURL`, конструктор [проверяет и нормализует его](../utils/README.md); без него соединения устанавливаются напрямую. Ошибки конфигурации возвращаются с префиксом `config:`.

Обработчик принимает HTTP/1.x. Запросы `CONNECT` устанавливают TCP-туннель, остальные запросы пересылаются только в абсолютной форме с URL схемы `http`. Для WebSocket Upgrade требуется HTTP/1.1. Проверка имени цели отклоняет `localhost`, loopback и неопределённые IP-адреса без DNS-разрешения.

## Таймауты

Поля `TimeoutConfig` можно не задавать. Для нулевых значений и значений ниже порога конструктор использует следующие минимумы:

| Поле | Назначение | Минимум |
| --- | --- | --- |
| `DialTimeout` | Установление соединения | 2 с |
| `IdleConnTimeout` | Допустимый простой CONNECT-туннеля | 70 с |
| `KeepAliveTimeout` | Интервал TCP keep-alive при пересылке HTTP-запросов | 15 с |

## Пример локального прокси-сервера

Сохраните пример как `main.go` и запустите `go run main.go`.

```go
package main

import (
    "log"
    "net/http"

    "git.overspace/proxy/simple"
)

func main() {
    handler, err := simple.New(&simple.Config{}, log.Default())
    if err != nil {
        log.Fatal(err)
    }
    log.Fatal(http.ListenAndServe("127.0.0.1:8080", handler))
}
```

Сервер доступен только на этой машине. Проверка HTTPS через прокси:

```sh
curl --noproxy "" --proxy http://127.0.0.1:8080 https://example.com/
```

Для плавной остановки приложения вызывайте и `http.Server.Shutdown`, и `handler.Shutdown`: стандартный сервер не закрывает захваченные через `Hijack` соединения.
