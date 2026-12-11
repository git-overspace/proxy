package selective

import (
	"fmt"

	"git.overspace/proxy"
	"git.overspace/proxy/selective/config"
	"git.overspace/proxy/selective/handler"
	"git.overspace/proxy/selective/rules"
	"git.overspace/proxy/selective/selector"
	"git.overspace/utils/log"
)

// Config задаёт правила маршрутизации и таймауты исходящих соединений.
type Config = config.SelectiveConfig

// SelectorFactory создаёт селектор правил маршрутизации.
type SelectorFactory = func() (rules.Selector, error)

// New создает экземпляр селективного прокси сервера.
func New(cfg Config, logger log.Logger, options ...Option) (proxy.Proxy, error) {
	selector, err := selector.New()
	if err != nil {
		return nil, fmt.Errorf("selector: %w", err)
	}

	return proxy.New(
		func() (proxy.Handler, error) {
			return handler.New(selector, cfg, logger)
		},
		logger,
	)
}
