package handler

import (
	"fmt"
	"net/http"

	"git.overspace/proxy"
	"git.overspace/proxy/handlers/config"
	"git.overspace/proxy/handlers/forward"
	"git.overspace/proxy/handlers/tunnel"
	"git.overspace/proxy/simple/utils"
	"git.overspace/utils/lifecycle"
	"git.overspace/utils/log"
)

type handlerGroup struct {
	connectHandler tunnel.TunnelHandler
	forwardHandler forward.ForwardHandler
}

type handler struct {
	lifeCycle lifecycle.LifeCycle
	handlerGroup
}

// New создает простой обработчик HTTP-proxy запросов.
func New(cf config.HandlerConfig, logger log.Logger) (proxy.Handler, error) {
	cfg, err := normalizeHandlerConfig(cf)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &handler{
		handlerGroup: handlerGroup{
			connectHandler: tunnel.New(cfg.dialTimeout, cfg.idleConnTimeout, cfg.proxyURL),
			forwardHandler: forward.New(cfg.dialTimeout, cfg.keepAliveTimeout, cfg.proxyURL, logger),
		},
	}, nil
}

// ServeHTTP обрабатывает входящий HTTP-запрос.
func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
