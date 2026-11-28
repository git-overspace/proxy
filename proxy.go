package proxy

import (
	"fmt"
	"net/http"
	"net/url"
	"time"

	"git.overspace/proxy/forward"
	"git.overspace/proxy/tunnel"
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
}

type component struct {
	lifeCycle      lifecycle.LifeCycle
	connectHandler tunnel.TunnelHandler
	forwardHandler forward.ForwardHandler
	log            log.Logger
}

// New создает экземпляр компонента, который подключенный в качестве обработчика запросов
// к [http.Serve] в паре реализуют HTTP-proxy сервер.
func New(cf configFactory, log log.Logger) (Proxy, error) {
	cfg, err := cf.newConfig()
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &component{
		lifeCycle:      lifecycle.New(),
		connectHandler: tunnel.New(cfg.dialTimeout, cfg.idleTimeout, cfg.proxyURL),
		forwardHandler: forward.New(cfg.dialTimeout, cfg.keepAliveTimeout, cfg.proxyURL),
		log:            log,
	}, nil
}
