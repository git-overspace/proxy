package simple

import (
	"git.overspace/proxy"
	"git.overspace/proxy/simple/config"
	"git.overspace/proxy/simple/handler"

	"git.overspace/utils/log"
)

// Config задаёт вышестоящий прокси и таймауты исходящих соединений.
type Config = config.SimpleConfig

// Proxy создает экземпляр простого прокси сервера.
func Proxy(cfg Config, logger log.Logger) (proxy.Proxy, error) {
	return proxy.New(
		func() (proxy.Handler, error) {
			return handler.New(cfg, logger)
		},
		logger,
	)
}
