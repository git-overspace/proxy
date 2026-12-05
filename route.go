package proxy

import (
	"net"
	"net/http"

	"git.overspace/proxy/forward"
	"git.overspace/proxy/tunnel"
)

type route struct {
	connectHandler http.Handler
	forwardHandler http.Handler
}

func (c *component) newRoutes(cfg *newConfig) {
	cache := make(map[string]route)
	build := func(a action) route {
		var handler http.Handler
		switch a.kind {
		case actionDrop:
			handler = http.HandlerFunc(drop)
		case actionHTTP:
			handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Connection", "close")
				http.Error(w, http.StatusText(a.status), a.status)
			})
		default:
			key := ""
			if a.proxyURL != nil {
				key = a.proxyURL.String()
			}
			if cached, ok := cache[key]; ok {
				return cached
			}
			connect := tunnel.New(cfg.dialTimeout, cfg.idleTimeout, a.proxyURL)
			forward := forward.New(cfg.dialTimeout, cfg.keepAliveTimeout, a.proxyURL)
			result := route{connectHandler: connect, forwardHandler: forward}
			cache[key] = result
			c.resources = append(c.resources, forward, connect)
			return result
		}
		return route{connectHandler: handler, forwardHandler: handler}
	}
	c.defaultRoute = build(cfg.defaultAction)
	c.routes = make(map[string]route, len(cfg.rules))
	for key, a := range cfg.rules {
		c.routes[key] = build(a)
	}
}

func (c *component) selectRoute(host string) route {
	if c.selector != nil {
		if key, ok := c.selector.Select(NormalizeHostname(host)); ok {
			return c.routes[key]
		}
	}
	return c.defaultRoute
}

func drop(w http.ResponseWriter, _ *http.Request) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, "webserver doesn't support hijacking", http.StatusInternalServerError)
		return
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		tcp.SetLinger(0)
	}
	conn.Close()
}
