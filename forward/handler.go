package forward

import (
	"context"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"git.overspace/utils/lifecycle"
)

// ForwardHandler пересылает HTTP-прокси запросы в internet.
type ForwardHandler interface {
	http.Handler
	lifecycle.Closable
}

type component struct {
	httputil.ReverseProxy
	transport *http.Transport
}

// New создает экземпляр интерфейса [http.Handler] реализующего перенаправление HTTP-proxy запросов.
func New(dialTimeout, keepAliveTimeout time.Duration, proxyURL *url.URL) ForwardHandler {
	internetTransport := http.DefaultTransport.(*http.Transport).Clone()
	internetTransport.DialContext = (&net.Dialer{
		Timeout:   max(dialTimeout, 0),
		KeepAlive: max(keepAliveTimeout, 0),
	}).DialContext
	internetTransport.Proxy = http.ProxyURL(proxyURL)
	return &component{
		transport: internetTransport,
		ReverseProxy: httputil.ReverseProxy{
			Transport: internetTransport,
			Rewrite: func(req *httputil.ProxyRequest) {
				// Адрес назначения уже задан абсолютным URL входящего запроса.
				req.Out.Host = req.Out.URL.Host
				req.Out.URL.RawQuery = req.In.URL.RawQuery
			},
		},
	}
}

// Close освобождает свободные исходящие соединения.
func (c *component) Close() error {
	c.transport.CloseIdleConnections()
	return nil
}

// Shutdown освобождает свободные исходящие соединения.
func (c *component) Shutdown(_ context.Context) error {
	c.transport.CloseIdleConnections()
	return nil
}
