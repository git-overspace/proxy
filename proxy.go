package proxy

import (
	"fmt"
	"net/http"
	"net/url"
	"time"

	"git.overspace/proxy/rules"
	"git.overspace/utils/lifecycle"
	"git.overspace/utils/log"
)

// Proxy обрабатывает HTTP-прокси запросы.
type Proxy interface {
	http.Handler
	lifecycle.Closable
}

type newConfig struct {
	dialTimeout      time.Duration
	idleTimeout      time.Duration
	keepAliveTimeout time.Duration
	proxyURL         *url.URL
	rules            map[string]action
	defaultAction    action
	selector         rules.Selector
}

type component struct {
	lifeCycle    lifecycle.LifeCycle
	selector     rules.Selector
	routes       map[string]route
	defaultRoute route
	resources    []lifecycle.Closable
	log          log.Logger
}

// New создает экземпляр компонента, который подключенный в качестве обработчика запросов
// к [http.Serve] в паре реализуют HTTP-proxy сервер.
func New(cf configFactory, log log.Logger) (Proxy, error) {
	cfg, err := cf.newConfig()
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	c := &component{selector: cfg.selector, log: log}
	c.newRoutes(cfg)
	return c, nil
}
