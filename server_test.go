package proxy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestServerStopsOptionalHandler(t *testing.T) {
	for _, operation := range []string{"close", "shutdown"} {
		for _, kind := range []string{"nil", "plain", "closable"} {
			t.Run(operation+"/"+kind, func(t *testing.T) {
				want := errors.New("handler stop failed")
				closable := &stoppingHandler{closeErr: want, shutdownErr: want}
				var handler http.Handler
				switch kind {
				case "plain":
					handler = http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
				case "closable":
					handler = closable
				}
				server := &Server{Server: http.Server{Handler: handler}}
				for range 2 {
					var err error
					if operation == "close" {
						err = server.Close()
					} else {
						err = server.Shutdown(t.Context())
					}
					if kind == "closable" {
						if !errors.Is(err, want) {
							t.Fatalf("stop error = %v, want %v", err, want)
						}
					} else if err != nil {
						t.Fatal(err)
					}
				}
				if err := server.Server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
					t.Errorf("HTTP server after stop = %v, want ErrServerClosed", err)
				}
				if kind == "closable" {
					if operation == "close" && closable.closeCalls != 1 {
						t.Errorf("Close calls = %d, want 1", closable.closeCalls)
					}
					if operation == "shutdown" && (closable.shutdownCalls != 1 || closable.ctx != t.Context()) {
						t.Error("Shutdown did not pass the context exactly once")
					}
				}
			})
		}
	}
}

func TestServerCloseAfterShutdownTimeout(t *testing.T) {
	handler := &stoppingHandler{shutdownErr: context.DeadlineExceeded}
	server := &Server{Server: http.Server{Handler: handler}}
	if err := server.Shutdown(t.Context()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown() = %v, want deadline", err)
	}
	if handler.closeCalls != 0 {
		t.Fatal("Shutdown unexpectedly forced handler closure")
	}
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	if handler.closeCalls != 1 {
		t.Fatalf("Close calls = %d, want 1", handler.closeCalls)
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
	server := &Server{Server: http.Server{Handler: handler}}
	t.Cleanup(func() { server.Close() })
	result := server.AsyncServe(listener)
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
		t.Error("AsyncServe did not close its result channel after accept failure")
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

func startAsyncTestServer(t *testing.T, handler http.Handler) (*Server, <-chan error) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{Server: http.Server{Handler: handler}}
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
