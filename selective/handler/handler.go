package handler

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sync"

	"git.overspace/proxy"
	"git.overspace/proxy/handlers/forward"
	"git.overspace/proxy/handlers/tunnel"
	"git.overspace/proxy/selective/config"
	"git.overspace/proxy/selective/rules"
	"git.overspace/proxy/selective/utils"
	"git.overspace/utils/log"
)

type handlerGroup struct {
	connectHandler tunnel.TunnelHandler
	forwardHandler forward.ForwardHandler
}

type handler struct {
	http.Handler
	selector           rules.Selector
	createHandlerGroup func(upstream *url.URL) handlerGroup
	handlerGroups      sync.Map
}

// New создает селективный обработчик HTTP-proxy запросов.
func New(selector rules.Selector, cf config.SelectiveConfig, logger log.Logger) (proxy.Handler, error) {

	for key, value := range cf.Rules {
		if err := selector.AddRule(key, value); err != nil {
			return nil, fmt.Errorf("selector rule[%s] fail", key)
		}
	}

	cfg, _ := normalizeTimeoutConfig(cf)
	h := handler{
		selector: selector,
		createHandlerGroup: func(upstream *url.URL) handlerGroup {
			return handlerGroup{
				connectHandler: tunnel.New(cfg.dialTimeout, cfg.idleConnTimeout, upstream),
				forwardHandler: forward.New(cfg.dialTimeout, cfg.keepAliveTimeout, upstream, logger),
			}
		},
	}

	h.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.preHandler(r).ServeHTTP(w, r)
	})
	return &h, nil
}

// preHandler отрабатывает HTTP-запрос применяя первичные фильтры и определяет тип запроса.
func (h *handler) preHandler(r *http.Request) http.Handler {

	selectConnect := func(hg handlerGroup) http.Handler { return hg.connectHandler }
	selectForward := func(hg handlerGroup) http.Handler { return hg.forwardHandler }

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.ProtoMajor != 1:
			// HTTP/2.0 не поддерживается
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		case utils.IsLocalHost(r.URL.Hostname()):
			// Запросы на локальные ресурсы запрещены
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		case r.Method == "CONNECT":
			// Использован CONNECT метод, HTTP-proxy запрос на установление туннеля к internet ресурсу.
			h.ruleHandler(w, r, selectConnect)
		case r.URL.IsAbs():
			// Использована абсолютная форма URL, обычный HTTP-proxy запрос к internet ресурсу.
			h.ruleHandler(w, r, selectForward)
		default:
			// Все остальное запрещено
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		}
	})
}

// preHandler отрабатывает HTTP-запрос применяя полученные по hostname правила.
func (h *handler) ruleHandler(w http.ResponseWriter, r *http.Request, hgs func(hg handlerGroup) http.Handler) {
	var hg any
	var found bool
	rule := h.selector.SelectFor(utils.NormalizeHostname(r.URL.Hostname()))

	switch rule.Decision {
	case rules.Error:
		if code := rule.Error(); code > 0 {
			http.Error(w, http.StatusText(code), code)
		} else {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		}
	case rules.Direct:
		if hg, found = h.handlerGroups.Load(nil); !found {
			hg, _ = h.handlerGroups.LoadOrStore(nil, h.createHandlerGroup(nil))
		}
		hgs(hg.(handlerGroup)).ServeHTTP(w, r)
	case rules.Upstream:
		upstream := rule.Upstream()
		if hg, found = h.handlerGroups.Load(upstream); !found {
			hg, _ = h.handlerGroups.LoadOrStore(upstream, h.createHandlerGroup(upstream))
		}
		hgs(hg.(handlerGroup)).ServeHTTP(w, r)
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
