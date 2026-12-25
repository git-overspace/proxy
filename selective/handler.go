package selective

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sync"

	"git.overspace/proxy"
	"git.overspace/proxy/handlers/forward"
	"git.overspace/proxy/handlers/tunnel"
	"git.overspace/proxy/selective/rules"
	"git.overspace/proxy/selective/selector"
	"git.overspace/proxy/utils"
	"git.overspace/utils/log"
)

type handlerGroup struct {
	connectHandler proxy.Handler
	forwardHandler proxy.Handler
}

type handler struct {
	http.Handler
	selector           rules.Selector
	createHandlerGroup func(upstream *url.URL) handlerGroup

	mu            sync.Mutex
	handlerGroups map[*url.URL]handlerGroup
	closing       chan error
}

// DefaultSelector указывает, что New должен создать селектор по умалчиванию.
var DefaultSelector rules.Selector = nil

// New создает селективный обработчик HTTP-proxy запросов.
func New(ruleSelector rules.Selector, cf any, logger log.Logger) (proxy.Handler, error) {
	var cfg newConfig
	err := errors.New("hasn't proxy config")
	if c, ok := cf.(proxyConfig); ok {
		cfg, err = c.ProxyConfig().newConfig()
	}
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if ruleSelector == DefaultSelector {
		ruleSelector, err = selector.New(cfg.rules)
		if err != nil {
			return nil, fmt.Errorf("selector: %w", err)
		}
	}
	h := handler{
		selector: ruleSelector,
		createHandlerGroup: func(upstream *url.URL) handlerGroup {
			return handlerGroup{
				connectHandler: tunnel.New(cfg.dialTimeout, cfg.idleConnTimeout, upstream, logger),
				forwardHandler: forward.New(cfg.dialTimeout, cfg.keepAliveTimeout, upstream, logger),
			}
		},
		handlerGroups: make(map[*url.URL]handlerGroup),
		closing:       make(chan error),
	}
	h.Handler = http.HandlerFunc(h.preHandler)
	return &h, nil
}

// Selector возвращает селектор правил, используемый обработчиком для маршрутизации.
func (h *handler) Selector() rules.Selector {
	return h.selector
}

// Done возвращает канал который открыт до тех пор пока обработчик активен.
func (c *handler) Done() <-chan error {
	return c.closing
}

var selectConnect = func(hg handlerGroup) http.Handler { return hg.connectHandler }
var selectForward = func(hg handlerGroup) http.Handler { return hg.forwardHandler }

// preHandler отрабатывает HTTP-запрос применяя первичные фильтры и определяет тип запроса.
func (h *handler) preHandler(w http.ResponseWriter, r *http.Request) {
	select {
	case <-h.closing:
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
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
		h.ruleHandler(w, r, selectConnect)
	case r.URL.IsAbs():
		// Использована абсолютная форма URL, обычный HTTP-proxy запрос к internet ресурсу.
		h.ruleHandler(w, r, selectForward)
	default:
		// Все остальное запрещено
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
	}
}

// preHandler отрабатывает HTTP-запрос применяя полученные по hostname правила.
func (h *handler) ruleHandler(w http.ResponseWriter, r *http.Request, hgs func(hg handlerGroup) http.Handler) {
	rule := h.selector.SelectFor(utils.NormalizeHostname(r.URL.Hostname()))

	switch rule.Decision {
	case rules.Error:
		if code := rule.Error(); code > 0 {
			http.Error(w, http.StatusText(code), code)
		} else {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		}
	case rules.Direct, rules.Upstream:
		group, ok := h.getHandlerGroup(rule.Upstream())
		if !ok {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		hgs(group).ServeHTTP(w, r)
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

func (h *handler) getHandlerGroup(upstream *url.URL) (handlerGroup, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	select {
	case <-h.closing:
		return handlerGroup{}, false
	default:
	}
	group, found := h.handlerGroups[upstream]
	if !found {
		group = h.createHandlerGroup(upstream)
		h.handlerGroups[upstream] = group
	}
	return group, true
}
