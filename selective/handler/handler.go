package handler

import (
	"fmt"
	"net"
	"net/http"
	"net/url"

	"git.overspace/proxy"
	"git.overspace/proxy/handlers/forward"
	"git.overspace/proxy/handlers/tunnel"
	"git.overspace/proxy/selective/config"
	"git.overspace/proxy/selective/rules"
	"git.overspace/proxy/selective/selector"
	"git.overspace/proxy/selective/utils"
	"git.overspace/utils/lifecycle"
	"git.overspace/utils/log"
)

type route struct {
	connectHandler http.Handler
	forwardHandler http.Handler
}

type handlerGroup []lifecycle.Closable

type handler struct {
	lifeCycle lifecycle.LifeCycle
	selector  selector.Selector
	routes    map[*url.URL]route
}

// New создает селективный обработчик HTTP-proxy запросов.
func New(selectorFactory selector.SelectorFactory, cf config.SelectiveConfig, logger log.Logger) (proxy.Handler, error) {
	cfg, err := handlerConfig(cf)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	selector, err := selectorFactory(cfg.rules)
	if err != nil {
		return nil, fmt.Errorf("selector: %w", err)
	}

	c := handler{
		selector: selector,
		routes: map[*url.URL]route{
			nil: route{
				connectHandler: tunnel.New(cfg.dialTimeout, cfg.idleConnTimeout, nil),
				forwardHandler: forward.New(cfg.dialTimeout, cfg.keepAliveTimeout, nil, logger),
			},
		},
	}
	for _, key := range selector.Upstreams() {
		if key == nil {
			continue
		}
		// Ключ должен оставаться указателем, возвращаемым пользовательским селектором.
		// Но URL на всякий случай нормализуем перед использованием
		upstream, err := utils.ValidateProxyURL(key.String())
		if err != nil {
			return nil, fmt.Errorf("selector upstream: %w", err)
		}
		c.routes[key] = route{
			connectHandler: tunnel.New(cfg.dialTimeout, cfg.idleConnTimeout, upstream),
			forwardHandler: forward.New(cfg.dialTimeout, cfg.keepAliveTimeout, upstream, logger),
		}
	}

	return &c, nil
}

func (h *handler) routedHandler(w http.ResponseWriter, r *http.Request, hs func(route) http.Handler) {
	rule := h.selector.SelectFor(utils.NormalizeHostname(r.URL.Hostname()))
	switch rule.Decision {
	case rules.Error:
		if code := rule.Error(); code > 0 {
			http.Error(w, http.StatusText(code), code)
		} else {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		}
	case rules.Direct:
		hs(h.routes[nil]).ServeHTTP(w, r)
	case rules.Upstream:
		if proxy := rule.Upstream(); proxy != nil {
			hs(h.routes[proxy]).ServeHTTP(w, r)
		} else {
			http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
		}
	default: // + rules.Reset:
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		if tcp, ok := conn.(*net.TCPConn); ok {
			tcp.SetLinger(0)
		}
		conn.Close()
	}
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
		h.routedHandler(w, r, func(r route) http.Handler { return r.connectHandler })
	case r.URL.IsAbs():
		// Использована абсолютная форма URL, обычный HTTP-proxy запрос к internet ресурсу.
		h.routedHandler(w, r, func(r route) http.Handler { return r.forwardHandler })
	default:
		// Все остальное запрещено
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
	}
}
