package tunnel

import (
	"context"
	"errors"
	"io"
	stdlog "log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"git.overspace/proxy"
	"git.overspace/utils/log"
)

type component struct {
	proxyURL    *url.URL
	dialTimeout time.Duration
	idleTimeout time.Duration
	errorLog    *stdlog.Logger
	// mu защищает регистрацию туннелей и передачу сокетов в реестр остановки.
	mu       sync.Mutex
	stopping bool
	sessions map[*session]struct{}
	done     chan struct{}

	// closing сообщает о начале остановки, done — об опустевшем реестре туннелей.
	closing chan error
	once    sync.Once
}

type session struct {
	client net.Conn
	remote net.Conn
	// cancel обнуляется после установления туннеля.
	cancel context.CancelFunc
}

// New создает экземпляр интерфейса [http.Handler] реализующего туннелирование HTTP-proxy запросов.
func New(dialTimeout time.Duration, idleTimeout time.Duration, proxyURL *url.URL, logger log.Logger) proxy.Handler {
	return &component{
		dialTimeout: dialTimeout,
		idleTimeout: idleTimeout,
		proxyURL:    proxyURL,
		errorLog:    log.ErrorLog(log.SafeLog(logger)),
		sessions:    make(map[*session]struct{}),
		done:        make(chan struct{}),
		closing:     make(chan error),
	}
}

// Done возвращает канал который открыт до тех пор пока обработчик активен.
func (c *component) Done() <-chan error {
	return c.closing
}

// ServeHTTP создает TCP туннель для пересылки трафика HTTP-запроса.
func (c *component) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	select {
	case _, open := <-c.closing:
		if !open {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
	default:
	}

	if r.Method != "CONNECT" {
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "webserver doesn't support hijacking", http.StatusInternalServerError)
		return
	}
	// После Hijack сокетом владеет обработчик, а не HTTP-сервер.
	// Установлением управляет собственный контекст, который может отменить stop.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &session{cancel: cancel}
	c.mu.Lock()
	if c.stopping {
		c.mu.Unlock()
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	// Регистрируем установление ещё до Hijack: Shutdown должен учитывать
	// и те запросы, для которых клиентский сокет пока не получен.
	c.sessions[s] = struct{}{}
	c.mu.Unlock()
	defer c.remove(s)

	conn, rw, err := hj.Hijack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer conn.Close()
	c.mu.Lock()
	// Если stop уже прошёл, он не мог закрыть ещё не зарегистрированный сокет.
	if c.stopping {
		c.mu.Unlock()
		return
	}
	s.client = conn
	c.mu.Unlock()
	c.serveTunnel(ctx, s, rw.Reader, r.URL.Host)
}

// serveTunnel устанавливает соединение с целью и подтверждает CONNECT,
// прежде чем передать оба сокета двусторонней пересылке.
func (c *component) serveTunnel(parent context.Context, s *session, clientReader io.Reader, target string) {
	conn := s.client
	var ctx context.Context
	var cancel context.CancelFunc
	if c.dialTimeout > 0 {
		ctx, cancel = context.WithTimeout(parent, c.dialTimeout)
	} else {
		ctx, cancel = context.WithCancel(parent)
	}
	defer cancel()
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}

	remote, remoteReader, err := c.dial(ctx, target)
	if err != nil {
		// Остановка отменяет родительский контекст, а таймаут установки — только ctx.
		if parent.Err() == nil {
			c.errorLog.Printf("CONNECT %q failed: %s", target, connectFailureReason(err))
		}
		c.responseError(conn, err)
		return
	}
	defer remote.Close()
	c.mu.Lock()
	if c.stopping {
		c.mu.Unlock()
		return
	}
	s.remote = remote
	c.mu.Unlock()
	// До успешной записи ответа 200 сеанс всё ещё в стадии установления:
	// Shutdown должен суметь прервать и саму запись, если клиент не читает.
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	conn.SetDeadline(time.Time{})
	cancel()
	c.mu.Lock()
	if c.stopping {
		c.mu.Unlock()
		return
	}
	// Таймаут установления больше не действует; плавная остановка оставит
	// этот туннель активным до завершения обмена или принудительного закрытия.
	s.cancel = nil
	c.mu.Unlock()
	c.relay(conn, remote, clientReader, remoteReader)
}

// responseError возвращает клиенту только HTTP-статус и стандартный текст ошибки,
// не раскрывая детали подключения к вышестоящему прокси.
func (c *component) responseError(conn net.Conn, err error) {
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
	if c.dialTimeout > 0 {
		conn.SetWriteDeadline(time.Now().Add(c.dialTimeout))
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
