package proxy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"git.overspace/utils/lifecycle"
	"git.overspace/utils/log"
)

type testConfig struct{}

func (*testConfig) SimpleConfig() SimpleConfig       { return SimpleConfig{} }
func (*testConfig) SelectiveConfig() SelectiveConfig { return SelectiveConfig{} }

func TestNew(t *testing.T) {
	cfg := &testConfig{}
	handler := &stoppingHandler{}
	var calls int
	srv, err := New(func(got ConfigFactory, logger log.Logger, _ ...Option) (Handler, error) {
		calls++
		if got != cfg || logger != nil {
			t.Errorf("factory received unexpected config or logger: %v, %v", got, logger)
		}
		return handler, nil
	}, cfg, nil)
	if err != nil || srv == nil || srv.Handler != handler || calls != 1 {
		t.Fatalf("New() = %v, %v; factory calls = %d", srv, err, calls)
	}
	if p := srv.Protocols; p == nil || !p.HTTP1() || p.HTTP2() || p.UnencryptedHTTP2() {
		t.Fatalf("server protocols = %v, want HTTP/1 only", p)
	}

	want := errors.New("factory failed")
	srv, err = New(func(ConfigFactory, log.Logger, ...Option) (Handler, error) {
		return nil, want
	}, cfg, nil)
	if srv != nil || !errors.Is(err, want) || err.Error() != "proxy handler: factory failed" {
		t.Fatalf("New() = %v, %v; want a factory diagnostic", srv, err)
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
			if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				t.Errorf("HTTP server after stop = %v, want ErrServerClosed", err)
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

func TestServerAsyncServeAcceptFailure(t *testing.T) {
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
	result := server.AsyncServe(counted)
	select {
	case err, ok := <-result:
		if !ok || !errors.Is(err, net.ErrClosed) {
			t.Fatalf("AsyncServe result = %v, %t; want closed listener error", err, ok)
		}
	case <-time.After(time.Second):
		t.Fatal("AsyncServe did not report accept failure")
	}
	select {
	case _, ok := <-result:
		if ok {
			t.Error("AsyncServe sent more than one result")
		}
	case <-time.After(time.Second):
		t.Fatal("AsyncServe did not close its result channel after accept failure")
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
}

type countedListener struct {
	net.Listener
	closeCalls int
}

func (l *countedListener) Close() error {
	l.closeCalls++
	return l.Listener.Close()
}

func TestServerAsyncServeClose(t *testing.T) {
	handler := &stoppingHandler{closeErr: errors.New("handler close failed")}
	server, result := startAsyncTestServer(t, handler)
	if err := server.Close(); !errors.Is(err, handler.closeErr) {
		t.Fatalf("Close() = %v, want handler error", err)
	}
	select {
	case err, ok := <-result:
		if ok {
			t.Errorf("AsyncServe result = %v; want a closed channel without a serving error", err)
		}
	case <-time.After(time.Second):
		t.Fatal("AsyncServe did not close its result channel")
	}
	if handler.closeCalls != 1 {
		t.Errorf("handler Close calls = %d, want 1", handler.closeCalls)
	}
}

func TestServerAsyncServePreservesGracefulShutdown(t *testing.T) {
	handler := &waitingServerHandler{
		shutdownStarted: make(chan struct{}),
		release:         make(chan struct{}),
		closed:          make(chan struct{}),
	}
	server, result := startAsyncTestServer(t, handler)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	defer close(handler.release)
	finished := make(chan error, 1)
	go func() { finished <- server.Shutdown(ctx) }()
	t.Cleanup(func() {
		select {
		case <-finished:
		case <-time.After(time.Second):
			t.Error("Shutdown did not finish after releasing the handler")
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
}

func startAsyncTestServer(t *testing.T, handler Handler) (*server, <-chan error) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := newTestServer(t, handler)
	t.Cleanup(func() {
		server.Close()
		listener.Close()
	})
	return server, server.AsyncServe(listener)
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
func newTestServer(t *testing.T, handler Handler) *server {
	t.Helper()
	srv, err := New(func(ConfigFactory, log.Logger, ...Option) (Handler, error) {
		return handler, nil
	}, nil, nil)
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
