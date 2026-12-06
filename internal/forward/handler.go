package forward

import (
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"git.overspace/proxy/internal/utils"
	"git.overspace/utils/lifecycle"
	"git.overspace/utils/log"
)

// ForwardHandler пересылает HTTP-прокси запросы в internet.
type ForwardHandler interface {
	http.Handler
	lifecycle.Closable
}

type component struct {
	httputil.ReverseProxy
	transport *http.Transport

	upgradeMu   sync.Mutex
	upgrades    map[*upgradeWriter]struct{}
	upgradeDone chan struct{}
}

// New создает экземпляр интерфейса [http.Handler] реализующего перенаправление HTTP-proxy запросов.
func New(dialTimeout, keepAliveTimeout time.Duration, proxyURL *url.URL, logger log.Logger) ForwardHandler {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	dialer := &net.Dialer{
		Timeout:   max(dialTimeout, 0),
		KeepAlive: max(keepAliveTimeout, 0),
	}
	internetTransport := &http.Transport{
		Protocols:             protocols,
		DialContext:           dialer.DialContext,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		ExpectContinueTimeout: time.Second,
		Proxy:                 http.ProxyURL(proxyURL),
	}
	return &component{
		transport: internetTransport,
		upgrades:  make(map[*upgradeWriter]struct{}),
		ReverseProxy: httputil.ReverseProxy{
			Transport: internetTransport,
			ErrorLog:  utils.StdLogger(logger),
			Rewrite: func(req *httputil.ProxyRequest) {
				// Адрес назначения уже задан абсолютным URL входящего запроса.
				req.Out.Host = req.Out.URL.Host
				req.Out.URL.RawQuery = req.In.URL.RawQuery
			},
			ModifyResponse: func(res *http.Response) error {
				if res.StatusCode == http.StatusSwitchingProtocols &&
					(res.Request == nil || !isWebSocket(res.Request.Header) || !isWebSocket(res.Header)) {
					return errors.New("unexpected protocol switch from upstream")
				}
				return nil
			},
		},
	}
}

// ServeHTTP пересылает запрос и отслеживает захваченное при смене протокола соединение.
func (c *component) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.ProtoMajor != 1 || r.URL.Scheme != "http" {
		http.Error(w, "forwarding requires HTTP/1.x and an http URL", http.StatusBadRequest)
		return
	}
	if r.Header.Get("Upgrade") == "" {
		c.ReverseProxy.ServeHTTP(w, r)
		return
	}
	if r.ProtoMinor != 1 || !isWebSocket(r.Header) {
		http.Error(w, "only WebSocket upgrade over HTTP/1.1 is supported", http.StatusBadRequest)
		return
	}
	upgrade := &upgradeWriter{ResponseWriter: w, owner: c}
	defer upgrade.release()
	c.ReverseProxy.ServeHTTP(upgrade, r)
}

func isWebSocket(header http.Header) bool {
	return strings.EqualFold(header.Get("Upgrade"), "websocket")
}
