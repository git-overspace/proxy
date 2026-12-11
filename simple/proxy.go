package simple

import (
	"git.overspace/proxy"
	"git.overspace/proxy/handlers"
	"git.overspace/proxy/simple/handler"

	"git.overspace/utils/log"
)

// Config задаёт конфигурацию простого обработчика HTTP-proxy запросов.
type Config = handlers.Config

// Proxy создает экземпляр простого прокси сервера.
func Proxy(cfg Config, logger log.Logger) (proxy.Proxy, error) {
	return proxy.New(
		func() (proxy.Handler, error) {
			return handler.New(cfg, logger)
		},
		logger,
	)
}
