package selective

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sync"

	"git.overspace/proxy"
	"git.overspace/proxy/internal/forward"
	"git.overspace/proxy/internal/tunnel"
	"git.overspace/proxy/internal/utils"
	"git.overspace/utils/lifecycle"
	"git.overspace/utils/log"
)

type route struct {
	connectHandler http.Handler
	forwardHandler http.Handler
}

type handlerGroup []lifecycle.Closable

type component struct {
	lifeCycle lifecycle.LifeCycle
	selector  Selector
	routes    map[*url.URL]route
}

// Proxy фабрика селективных обработчиков HTTP-proxy запросов.
func Proxy(cf proxy.ConfigFactory, log log.Logger, options ...proxy.Option) (proxy.Handler, error) {
	opts := applyOptions(options...)
	cfg, err := normalizeCfg(cf.SelectiveConfig())
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}

	factory := opts.selectorFactory
	if factory == nil {
		factory = newSelector
	}
	selector, err := factory(cfg.rules)
	if err != nil {
		return nil, fmt.Errorf("selector: %w", err)
	}

	c := component{
		selector: selector,
		routes: map[*url.URL]route{
			nil: route{
				connectHandler: tunnel.New(cfg.dialTimeout, cfg.idleConnTimeout, nil),
				forwardHandler: forward.New(cfg.dialTimeout, cfg.keepAliveTimeout, nil, log),
			},
		},
	}
	for _, key := range selector.Upstreams() {
		if key == nil {
			continue
		}
		upstream := key
		if opts.selectorFactory != nil {
			// Ключ должен оставаться указателем, возвращаемым пользовательским селектором.
			upstream, err = utils.ValidateProxyURL(key.String())
			if err != nil {
				return nil, fmt.Errorf("selector upstream: %w", err)
			}
		}
		c.routes[key] = route{
			connectHandler: tunnel.New(cfg.dialTimeout, cfg.idleConnTimeout, upstream),
			forwardHandler: forward.New(cfg.dialTimeout, cfg.keepAliveTimeout, upstream, log),
		}
	}
	return &c, nil
}

func (c *component) routedHandler(w http.ResponseWriter, r *http.Request, hs func(route) http.Handler) {
	rule := c.selector.SelectFor(utils.NormalizeHostname(r.URL.Hostname()))
	switch rule.Decision {
	case Error:
		if code := rule.Error(); code > 0 {
			http.Error(w, http.StatusText(code), code)
		} else {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		}
	case Direct:
		hs(c.routes[nil]).ServeHTTP(w, r)
	case Upstream:
		if proxy := rule.Upstream(); proxy != nil {
			hs(c.routes[proxy]).ServeHTTP(w, r)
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
		c.routedHandler(w, r, func(r route) http.Handler { return r.connectHandler })
	case r.URL.IsAbs():
		// Использована абсолютная форма URL, обычный HTTP-proxy запрос к internet ресурсу.
		c.routedHandler(w, r, func(r route) http.Handler { return r.forwardHandler })
	default:
		// Все остальное запрещено
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
	}
}

func (c *component) handlers() handlerGroup {
	var handlers handlerGroup
	for _, route := range c.routes {
		if closable, ok := route.connectHandler.(lifecycle.Closable); ok {
			handlers = append(handlers, closable)
		}
		if closable, ok := route.forwardHandler.(lifecycle.Closable); ok {
			handlers = append(handlers, closable)
		}
	}
	return handlers
}

// Close немедленно закрывает обработку HTTP-proxy запросов.
func (c *component) Close() error {
	return c.lifeCycle.Close(c.handlers())
}

// Shutdown инициирует завершение и ожидает закрытия обработчика HTTP-proxy запросов.
func (c *component) Shutdown(ctx context.Context) error {
	err := c.lifeCycle.Shutdown(ctx, c.handlers())
	if !lifecycle.IsShutdownTimeout(err) {
		return err
	}
	return nil
}

// Close принудительно останавливает все обработчики маршрутов.
func (h handlerGroup) Close() error {
	errs := make([]error, 0, len(h))
	for _, handler := range h {
		errs = append(errs, handler.Close())
	}
	return errors.Join(errs...)
}

// Shutdown начинает остановку всех обработчиков, не дожидаясь завершения предыдущих.
func (h handlerGroup) Shutdown(ctx context.Context) error {
	errs := make([]error, len(h))
	var pending sync.WaitGroup
	for i, handler := range h {
		pending.Go(func() { errs[i] = handler.Shutdown(ctx) })
	}
	pending.Wait()
	return errors.Join(errs...)
}
