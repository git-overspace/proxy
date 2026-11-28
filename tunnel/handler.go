package tunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"git.overspace/utils/lifecycle"
)

// TunnelHandler создаёт TCP-туннели для HTTP CONNECT-запросов.
type TunnelHandler interface {
	http.Handler
	lifecycle.Closable
}

type component struct {
	proxyURL    *url.URL
	dialTimeout time.Duration
	idleTimeout time.Duration
	mu          sync.Mutex
	stopping    bool
	sessions    map[*session]struct{}
	done        chan struct{}
}

type session struct {
	client net.Conn
	remote net.Conn
	// cancel обнуляется после установления туннеля.
	cancel context.CancelFunc
}

// New создает экземпляр интерфейса [http.Handler] реализующего туннелирование HTTP-proxy запросов.
func New(dialTimeout time.Duration, idleTimeout time.Duration, proxyURL *url.URL) TunnelHandler {
	return &component{
		dialTimeout: dialTimeout,
		idleTimeout: idleTimeout,
		proxyURL:    proxyURL,
		sessions:    make(map[*session]struct{}),
		done:        make(chan struct{}),
	}
}

// ServeHTTP создает TCP туннель для пересылки трафика HTTP-запроса.
func (h *component) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "CONNECT" {
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "webserver doesn't support hijacking", http.StatusInternalServerError)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &session{cancel: cancel}
	h.mu.Lock()
	if h.stopping {
		h.mu.Unlock()
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	h.sessions[s] = struct{}{}
	h.mu.Unlock()
	defer h.remove(s)

	conn, rw, err := hj.Hijack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer conn.Close()
	h.mu.Lock()
	if h.stopping {
		h.mu.Unlock()
		return
	}
	s.client = conn
	h.mu.Unlock()
	h.serveTunnel(ctx, s, rw.Reader, r.URL.Host)
}

func (h *component) serveTunnel(parent context.Context, s *session, clientReader io.Reader, target string) {
	conn := s.client
	var ctx context.Context
	var cancel context.CancelFunc
	if h.dialTimeout > 0 {
		ctx, cancel = context.WithTimeout(parent, h.dialTimeout)
	} else {
		ctx, cancel = context.WithCancel(parent)
	}
	defer cancel()
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}

	remote, remoteReader, err := h.dial(ctx, target)
	if err != nil {
		h.responseError(conn, err)
		return
	}
	defer remote.Close()
	h.mu.Lock()
	if h.stopping {
		h.mu.Unlock()
		return
	}
	s.remote = remote
	h.mu.Unlock()
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	conn.SetDeadline(time.Time{})
	cancel()
	h.mu.Lock()
	if h.stopping {
		h.mu.Unlock()
		return
	}
	s.cancel = nil
	h.mu.Unlock()
	h.relay(conn, remote, clientReader, remoteReader)
}

func (h *component) responseError(conn net.Conn, err error) {
	status := http.StatusBadGateway
	var proxyStatus proxyStatusError
	var netErr net.Error
	switch {
	case errors.As(err, &proxyStatus):
		if proxyStatus >= 300 && proxyStatus != http.StatusProxyAuthRequired {
			status = int(proxyStatus)
		}
	case errors.As(err, &netErr) && netErr.Timeout():
		status = http.StatusGatewayTimeout
	}
	if h.dialTimeout > 0 {
		conn.SetWriteDeadline(time.Now().Add(h.dialTimeout))
	}
	body := http.StatusText(status) + "\n"
	response := &http.Response{
		StatusCode: status,
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header: http.Header{
			"Content-Type":           {"text/plain; charset=utf-8"},
			"X-Content-Type-Options": {"nosniff"},
		},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
		Close:         true,
	}
	response.Write(conn)
}
