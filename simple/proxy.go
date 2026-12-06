package simple

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"git.overspace/proxy"
	"git.overspace/proxy/internal/forward"
	"git.overspace/proxy/internal/tunnel"
	"git.overspace/proxy/internal/utils"
	"git.overspace/utils/lifecycle"
	"git.overspace/utils/log"
)

type component struct {
	lifeCycle lifecycle.LifeCycle
	handlerGroup
	log log.Logger
}

type handlerGroup struct {
	connectHandler tunnel.TunnelHandler
	forwardHandler forward.ForwardHandler
}

// Proxy фабрика простых обработчиков HTTP-proxy запросов.
func Proxy(cf proxy.ConfigFactory, log log.Logger, _ ...proxy.Option) (proxy.Handler, error) {
	cfg, err := normalizeCfg(cf.SimpleConfig())
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &component{
		handlerGroup: handlerGroup{
			connectHandler: tunnel.New(cfg.dialTimeout, cfg.idleConnTimeout, cfg.proxyURL),
			forwardHandler: forward.New(cfg.dialTimeout, cfg.keepAliveTimeout, cfg.proxyURL),
		},
		log: log,
	}, nil
}

// ServeHTTP обрабатывает входящий HTTP-запрос.
func (c *component) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.ProtoMajor != 1:
		// HTTP/2.0 не поддерживается
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
	case utils.IsLocalHost(r.URL.Hostname()):
		// Запросы на локальные ресурсы запрещены
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
	case r.Method == "CONNECT":
		// Использован CONNECT метод, HTTP-proxy запрос на установление туннеля к internet ресурсу.
		c.connectHandler.ServeHTTP(w, r)
	case r.URL.IsAbs():
		// Использована абсолютная форма URL, обычный HTTP-proxy запрос к internet ресурсу.
		c.forwardHandler.ServeHTTP(w, r)
	default:
		// Все остальное запрещено
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
	}
}

// Close немедленно закрывает обработку HTTP-proxy запросов.
func (c *component) Close() error {
	return c.lifeCycle.Close(c.handlerGroup)
}

// Shutdown индицирует завершение и ожидает закрытия обработчика HTTP-proxy запросов.
func (c *component) Shutdown(ctx context.Context) error {
	err := c.lifeCycle.Shutdown(ctx, c.handlerGroup)
	if !lifecycle.IsShutdownTimeout(err) {
		return err
	}
	return nil
}

// Close принудительно останавливает оба обработчика.
func (h handlerGroup) Close() error {
	return errors.Join(h.forwardHandler.Close(), h.connectHandler.Close())
}

// Shutdown останавливает оба обработчика, не откладывая остановку одного до завершения другого.
func (h handlerGroup) Shutdown(ctx context.Context) error {
	forwardDone := make(chan error, 1)
	go func() { forwardDone <- h.forwardHandler.Shutdown(ctx) }()
	connectErr := h.connectHandler.Shutdown(ctx)
	return errors.Join(<-forwardDone, connectErr)
}
