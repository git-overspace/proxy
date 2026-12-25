package simple

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"git.overspace/lifecycle"
	"git.overspace/proxy"
	"git.overspace/proxy/handlers/forward"
	"git.overspace/proxy/handlers/tunnel"
	"git.overspace/proxy/utils"
	"git.overspace/utils/log"
)

type handler struct {
	closer         lifecycle.Closer
	connectHandler proxy.Handler
	forwardHandler proxy.Handler
	closing        chan error
	once           sync.Once
}

// New создает простой обработчик HTTP-proxy запросов.
func New(cf any, logger log.Logger) (proxy.Handler, error) {
	var cfg newConfig
	err := errors.New("hasn't proxy config")
	if c, ok := cf.(proxyConfig); ok {
		cfg, err = c.ProxyConfig().newConfig()
	}
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &handler{
		connectHandler: tunnel.New(cfg.dialTimeout, cfg.idleConnTimeout, cfg.proxyURL, logger),
		forwardHandler: forward.New(cfg.dialTimeout, cfg.keepAliveTimeout, cfg.proxyURL, logger),
		closing:        make(chan error),
	}, nil
}

// Done возвращает канал который открыт до тех пор пока обработчик активен.
func (c *handler) Done() <-chan error {
	return c.closing
}

// ServeHTTP обрабатывает входящий HTTP-запрос.
func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	select {
	case _, open := <-h.closing:
		if !open {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
	default:
	}

	switch {
	case r.ProtoMajor != 1:
		// HTTP/2.0 не поддерживается
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
	case utils.IsLocalHost(r.URL.Hostname()):
		// Запросы на локальные ресурсы запрещены
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
	case r.Method == "CONNECT":
		// Использован CONNECT метод, HTTP-proxy запрос на установление туннеля к internet ресурсу.
		h.connectHandler.ServeHTTP(w, r)
	case r.URL.IsAbs():
		// Использована абсолютная форма URL, обычный HTTP-proxy запрос к internet ресурсу.
		h.forwardHandler.ServeHTTP(w, r)
	default:
		// Все остальное запрещено
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
	}
}

// Abort прерывает работу обработчика без ожидания завершения текущих операций.
func (h *handler) Abort() error {
	h.once.Do(func() {
		close(h.closing)
	})
	return h.closer.Abort(h.connectHandler, h.forwardHandler)
}

// Shutdown инициирует завершение и ожидает закрытия обработчика HTTP-proxy запросов.
func (h *handler) Shutdown(ctx context.Context) error {
	h.once.Do(func() {
		close(h.closing)
	})
	return h.closer.AsyncShutdown(ctx, nil, h.connectHandler, h.forwardHandler)
}
