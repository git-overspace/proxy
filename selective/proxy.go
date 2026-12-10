package selective

import (
	"git.overspace/proxy"
	"git.overspace/proxy/selective/config"
	"git.overspace/proxy/selective/handler"
	"git.overspace/proxy/selective/selector"
	"git.overspace/utils/log"
	"git.overspace/utils/opts"
)

// Config задаёт правила маршрутизации и таймауты исходящих соединений.
type Config = config.SelectiveConfig

// New создает экземпляр селективного прокси сервера.
func New(cfg Config, logger log.Logger, options ...Option) (proxy.Proxy, error) {
	opts := opts.Apply(options...)

	if opts.selectorFactory == nil {
		opts.selectorFactory = selector.New
	}

	return proxy.New(
		func() (proxy.Handler, error) {
			return handler.New(opts.selectorFactory, cfg, logger)
		},
		logger,
	)
}
