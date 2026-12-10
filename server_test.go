package proxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"git.overspace/utils/lifecycle"
	projectlog "git.overspace/utils/log"
)

func TestNew(t *testing.T) {
	handler := &stoppingHandler{}
	var messages bytes.Buffer
	logger := projectlog.New(log.New(&messages, "", 0), log.New(io.Discard, "", 0))
	var calls int
	srv, err := New(func() (Handler, error) {
		calls++
		return handler, nil
	}, logger)
	if err != nil || srv == nil || calls != 1 {
		t.Fatalf("New() = %v, %v; factory calls = %d", srv, err, calls)
	}
	configured, ok := srv.(*server)
	if !ok || configured.httpServer.Handler != handler {
		t.Fatalf("New() returned %T with an unexpected handler", srv)
	}
	if p := configured.httpServer.Protocols; p == nil || !p.HTTP1() || p.HTTP2() || p.UnencryptedHTTP2() {
		t.Fatalf("server protocols = %v, want HTTP/1 only", p)
	}
	if configured.httpServer.ErrorLog == nil {
		t.Fatal("server error logger is not configured")
	}
	configured.httpServer.ErrorLog.Print("server diagnostic")
	if got := messages.String(); got != "server diagnostic\n" {
		t.Errorf("server log = %q", got)
	}

	want := errors.New("factory failed")
	srv, err = New(func() (Handler, error) {
		return nil, want
	}, nil)
	if srv != nil || !errors.Is(err, want) || err.Error() != "proxy handler: factory failed" {
		t.Fatalf("New() = %v, %v; want a factory diagnostic", srv, err)
	}
}

func TestNewWithServer(t *testing.T) {
	handler := &stoppingHandler{}
	var oldErrors, serverErrors bytes.Buffer
	logger := projectlog.New(log.New(&serverErrors, "", 0), log.New(io.Discard, "", 0))
	httpServer := &http.Server{
		Handler:           http.NotFoundHandler(),
		ReadHeaderTimeout: time.Second,
		ErrorLog:          log.New(&oldErrors, "", 0),
	}
	srv, err := New(func() (Handler, error) { return handler, nil }, logger, WithServer(httpServer))
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	configured := srv.(*server).httpServer
	if configured != httpServer || configured.Handler != handler || configured.ReadHeaderTimeout != time.Second {
		t.Fatal("New did not preserve the supplied server and install the factory handler")
	}
	configured.ErrorLog.Print("server diagnostic")
	if got := serverErrors.String(); got != "server diagnostic\n" {
		t.Errorf("configured error log = %q", got)
	}
	if got := oldErrors.String(); got != "" {
		t.Errorf("replaced error log = %q, want no output", got)
	}
}

func TestServerStopsHandlerOnce(t *testing.T) {
	for _, operation := range []string{"close", "shutdown"} {
		t.Run(operation, func(t *testing.T) {
			want := errors.New("handler stop failed")
			handler := &stoppingHandler{closeErr: want, shutdownErr: want}
			srv := newTestServer(t, handler)
			for range 2 {
				var err error
				if operation == "close" {
					err = srv.Close()
				} else {
					err = srv.Shutdown(t.Context())
				}
				if !errors.Is(err, want) {
					t.Fatalf("stop error = %v, want %v", err, want)
				}
			}
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			select {
			case err, open := <-srv.AsyncServe(listener):
				if open {
					t.Errorf("AsyncServe after stop returned %v, want a closed channel", err)
				}
			case <-time.After(time.Second):
				t.Error("AsyncServe did not stop after server closure")
			}
			if operation == "close" && handler.closeCalls != 1 {
				t.Errorf("Close calls = %d, want 1", handler.closeCalls)
			}
			if operation == "shutdown" && (handler.shutdownCalls != 1 || handler.ctx != t.Context()) {
				t.Error("Shutdown did not pass the context exactly once")
			}
		})
	}
}

func TestServerShutdownErrorPolicy(t *testing.T) {
	stopErr := errors.New("handler stop failed")
	for _, tt := range []struct {
		name        string
		shutdownErr error
		want        error
	}{
		{name: "deadline", shutdownErr: context.DeadlineExceeded},
		{name: "named timeout", shutdownErr: lifecycle.ErrTimeoutExceeded},
		{name: "cancellation", shutdownErr: context.Canceled, want: context.Canceled},
		{name: "mixed errors", shutdownErr: errors.Join(context.DeadlineExceeded, stopErr), want: stopErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			handler := &stoppingHandler{shutdownErr: tt.shutdownErr}
			srv := newTestServer(t, handler)
			if err := srv.Shutdown(t.Context()); !errors.Is(err, tt.want) {
				t.Fatalf("Shutdown() = %v, want %v", err, tt.want)
			}
			if handler.closeCalls != 0 {
				t.Fatal("Shutdown unexpectedly forced handler closure")
			}
			if err := srv.Close(); err != nil {
				t.Fatal(err)
			}
			if handler.closeCalls != 1 {
				t.Fatalf("Close calls = %d, want 1", handler.closeCalls)
			}
		})
	}
}

func TestServerAsyncServeContinuesOnOtherListeners(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	closeErr := errors.New("handler close failed")
	handler := &stoppingHandler{closeErr: closeErr}
	server := newTestServer(t, handler)
	t.Cleanup(func() { server.Close() })
	counted := &countedListener{Listener: listener}
	first, second := listenOnLoopback(t), listenOnLoopback(t)
	result := server.AsyncServe(first, counted, second)
	select {
	case err, ok := <-result:
		if !ok || !errors.Is(err, net.ErrClosed) {
			t.Fatalf("AsyncServe result = %v, %t; want closed listener error", err, ok)
		}
	case <-time.After(time.Second):
		t.Fatal("AsyncServe did not report accept failure")
	}
	transport := &http.Transport{}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	for _, listener := range []net.Listener{first, second} {
		response, err := client.Get("http://" + listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Errorf("GET %s returned %d, want %d", listener.Addr(), response.StatusCode, http.StatusOK)
		}
	}
	select {
	case err, open := <-result:
		t.Fatalf("AsyncServe ended while healthy listeners were serving: %v, open = %t", err, open)
	default:
	}
	if counted.closeCalls != 1 {
		t.Fatalf("listener Close calls = %d, want 1", counted.closeCalls)
	}
	if handler.closeCalls != 0 {
		t.Fatal("AsyncServe unexpectedly took ownership of handler cleanup")
	}
	if err := server.Close(); !errors.Is(err, closeErr) {
		t.Errorf("Close() = %v, want handler cleanup error", err)
	}
	if handler.closeCalls != 1 {
		t.Errorf("handler Close calls = %d, want 1", handler.closeCalls)
	}
	requireServeDone(t, result)
}

type countedListener struct {
	net.Listener
	closeCalls int
}

func (l *countedListener) Close() error {
	l.closeCalls++
	return l.Listener.Close()
}

func TestServerAsyncServePreservesGracefulShutdown(t *testing.T) {
	handler := &waitingServerHandler{
		shutdownStarted: make(chan struct{}),
		release:         make(chan struct{}),
		closed:          make(chan struct{}),
	}
	listener := listenOnLoopback(t)
	server := newTestServer(t, handler)
	t.Cleanup(func() { server.Close() })
	result := server.AsyncServe(listener)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	finished := make(chan struct{})
	var shutdownErr error
	go func() {
		shutdownErr = server.Shutdown(ctx)
		close(finished)
	}()
	t.Cleanup(func() {
		select {
		case <-finished:
		case <-time.After(time.Second):
			t.Error("Shutdown did not finish after canceling the context")
		}
	})
	select {
	case <-handler.shutdownStarted:
	case <-time.After(time.Second):
		t.Fatal("handler Shutdown did not start")
	}
	select {
	case err, ok := <-result:
		if ok {
			t.Errorf("AsyncServe result = %v; want normal channel closure", err)
		}
	case <-time.After(time.Second):
		t.Fatal("AsyncServe did not finish after the listener stopped")
	}
	select {
	case <-handler.closed:
		t.Error("AsyncServe forced Close while graceful Shutdown was still waiting")
	default:
	}
	select {
	case <-finished:
		t.Fatal("Shutdown finished before the handler was released")
	default:
	}
	close(handler.release)
	select {
	case <-finished:
		if shutdownErr != nil {
			t.Errorf("Shutdown() = %v, want nil", shutdownErr)
		}
	case <-time.After(time.Second):
		t.Fatal("Shutdown did not finish after releasing the handler")
	}
}

func listenOnLoopback(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	return listener
}

func requireServeDone(t *testing.T, result <-chan error) {
	t.Helper()
	select {
	case err, open := <-result:
		if open {
			t.Fatalf("AsyncServe returned %v, want a closed channel", err)
		}
	case <-time.After(time.Second):
		t.Fatal("AsyncServe did not close its result channel")
	}
}

type waitingServerHandler struct {
	shutdownStarted chan struct{}
	release         chan struct{}
	closed          chan struct{}
	closeOnce       sync.Once
}

func (*waitingServerHandler) ServeHTTP(http.ResponseWriter, *http.Request) {}

func (h *waitingServerHandler) Close() error {
	h.closeOnce.Do(func() { close(h.closed) })
	return nil
}

func (h *waitingServerHandler) Shutdown(ctx context.Context) error {
	close(h.shutdownStarted)
	select {
	case <-h.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func newTestServer(t *testing.T, handler Handler) Proxy {
	t.Helper()
	discard := log.New(io.Discard, "", 0)
	srv, err := New(func() (Handler, error) {
		return handler, nil
	}, projectlog.New(discard, discard))
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

type stoppingHandler struct {
	closeErr, shutdownErr     error
	closeCalls, shutdownCalls int
	ctx                       context.Context
}

func (*stoppingHandler) ServeHTTP(http.ResponseWriter, *http.Request) {}
func (h *stoppingHandler) Close() error {
	h.closeCalls++
	return h.closeErr
}
func (h *stoppingHandler) Shutdown(ctx context.Context) error {
	h.shutdownCalls++
	h.ctx = ctx
	return h.shutdownErr
}
