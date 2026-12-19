package forward

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"git.overspace/proxy"
	"git.overspace/utils/log"
)

type component struct {
	httputil.ReverseProxy
	transport *http.Transport

	// mu защищает реестр запросов, захваченные сокеты и переход к остановке.
	mu       sync.Mutex
	requests map[*request]struct{}
	// closing закрывается при начале остановки; done — после выхода последнего запроса.
	done    chan struct{}
	closing chan error
	once    sync.Once
}

type request struct {
	cancel context.CancelFunc
	conn   net.Conn
}

// New создает экземпляр компонента реализующего перенаправление HTTP-proxy запросов.
func New(dialTimeout, keepAliveTimeout time.Duration, proxyURL *url.URL, logger log.Logger) proxy.Handler {
	// Отдельный транспорт изолирует пул обработчика; HTTP/1.1 нужен для WebSocket Upgrade.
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
		requests:  make(map[*request]struct{}),
		ReverseProxy: httputil.ReverseProxy{
			Transport: internetTransport,
			ErrorLog:  log.ErrorLog(logger),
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
		closing: make(chan error),
	}
}

// Done возвращает канал который открыт до тех пор пока обработчик активен.
func (c *component) Done() <-chan error {
	return c.closing
}

// ServeHTTP пересылает запрос и отслеживает захваченное при смене протокола соединение.
func (c *component) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	select {
	case _, open := <-c.closing:
		if !open {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
	default:
	}

	if r.ProtoMajor != 1 || r.URL.Scheme != "http" {
		http.Error(w, "forwarding requires HTTP/1.x and an http URL", http.StatusBadRequest)
		return
	}
	upgrade := r.Header.Get("Upgrade") != ""
	if upgrade && (r.ProtoMinor != 1 || !isWebSocket(r.Header)) {
		http.Error(w, "only WebSocket upgrade over HTTP/1.1 is supported", http.StatusBadRequest)
		return
	}

	c.mu.Lock()
	// Остановка могла начаться после быстрой проверки closing. Проверка и запись
	// в реестр должны быть атомарными относительно stop.
	if c.done != nil {
		c.mu.Unlock()
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	active := &request{cancel: cancel}
	c.requests[active] = struct{}{}
	c.mu.Unlock()
	defer func() {
		cancel()
		c.release(active)
	}()

	if upgrade {
		// После Hijack сервер HTTP больше не владеет сокетом клиента. Обёртка
		// передаёт этот сокет реестру, чтобы Abort мог его закрыть.
		w = &upgradeWriter{ResponseWriter: w, owner: c, request: active}
	}
	c.ReverseProxy.ServeHTTP(w, r.WithContext(ctx))
}

// isWebSocket распознаёт значение Upgrade; остальные условия смены протокола проверяются отдельно.
func isWebSocket(header http.Header) bool {
	return strings.EqualFold(header.Get("Upgrade"), "websocket")
}
