package server

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"slices"
	"testing"
	"time"

	"git.overspace/lifecycle"
)

func TestAsyncServeHandlesHTTPOnAllListeners(t *testing.T) {
	first := newTestListener(t)
	second := newTestListener(t)
	started := make(chan string, 2)
	notified := make(chan string, 2)
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})
	server, err := New(handler, log.New(io.Discard, "", 0),
		WithOnListening(func(addr net.Addr) { started <- addr.String() }),
		WithOnListening(func(addr net.Addr) { notified <- addr.String() }),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Abort() })
	results := server.AsyncServe(first, second)
	client := &http.Client{Timeout: 5 * time.Second}
	t.Cleanup(client.CloseIdleConnections)

	for _, listener := range []net.Listener{first, second} {
		response, err := client.Get("http://" + listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusAccepted {
			t.Errorf("status at %s = %d, want %d", listener.Addr(), response.StatusCode, http.StatusAccepted)
		}
	}

	for i, events := range []<-chan string{started, notified} {
		got := make(map[string]bool, 2)
		for range 2 {
			select {
			case addr := <-events:
				got[addr] = true
			default:
				t.Fatalf("callback %d missed a listener startup", i+1)
			}
		}
		if !got[first.Addr().String()] || !got[second.Addr().String()] {
			t.Errorf("callback %d received %v, want both listener addresses", i+1, got)
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown(): %v", err)
	}
	if err, ok := readServeResult(t, results); ok {
		t.Errorf("AsyncServe() sent %v during shutdown, want closed channel", err)
	}
}

func TestShutdownClosesActiveConnectionWhenContextEnds(t *testing.T) {
	listener := newTestListener(t)
	started := make(chan struct{})
	stopped := make(chan struct{})
	handler := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(stopped)
	})
	server, err := New(handler, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Abort() })
	results := server.AsyncServe(listener)

	client := &http.Client{}
	t.Cleanup(client.CloseIdleConnections)
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+listener.Addr().String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	requestResult := make(chan error, 1)
	go func() {
		response, err := client.Do(request)
		if response != nil {
			response.Body.Close()
		}
		requestResult <- err
	}()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("request did not reach the handler")
	}

	stopping, stop := context.WithCancel(ctx)
	stop()
	if err := server.Shutdown(stopping); !errors.Is(err, context.Canceled) {
		t.Fatalf("Shutdown() = %v, want context.Canceled", err)
	}
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("handler did not stop after shutdown")
	}
	select {
	case err := <-requestResult:
		if err == nil {
			t.Error("active request completed without an error, want interrupted connection")
		}
	case <-ctx.Done():
		t.Fatal("client did not return after shutdown")
	}
	if err, ok := readServeResult(t, results); ok {
		t.Errorf("AsyncServe() sent %v during shutdown, want closed channel", err)
	}
}

func TestAsyncServeReportsFailureAndStopsOtherListeners(t *testing.T) {
	failed := newTestListener(t)
	other := newTestListener(t)
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	server, err := New(handler, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Abort() })

	results := server.AsyncServe(failed, other)
	client := &http.Client{Timeout: 5 * time.Second}
	t.Cleanup(client.CloseIdleConnections)
	for _, listener := range []net.Listener{failed, other} {
		response, err := client.Get("http://" + listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
	}

	if err := failed.Close(); err != nil {
		t.Fatal(err)
	}
	if err, ok := readServeResult(t, results); !ok || !errors.Is(err, net.ErrClosed) {
		t.Fatalf("AsyncServe() received (%v, %t), want net.ErrClosed", err, ok)
	}
	if err, ok := readServeResult(t, results); ok {
		t.Errorf("AsyncServe() sent %v after its first error, want closed channel", err)
	}

	conn, err := net.DialTimeout("tcp", other.Addr().String(), 5*time.Second)
	if err == nil {
		conn.Close()
		t.Error("other listener still accepts connections after AsyncServe returned")
	}
}

type testClosableHandler struct {
	http.Handler
	shutdown func(context.Context) error
	abort    func() error
}

func (h *testClosableHandler) Shutdown(ctx context.Context) error { return h.shutdown(ctx) }

func (h *testClosableHandler) Abort() error { return h.abort() }

func TestServerStopsClosableHandler(t *testing.T) {
	shutdownErr := errors.New("handler shutdown failed")
	abortErr := errors.New("handler abort failed")
	tests := []struct {
		name string
		stop func(*testing.T, Server) error
		want []error
	}{
		{
			name: "shutdown",
			stop: func(t *testing.T, s Server) error { return s.Shutdown(t.Context()) },
			want: []error{shutdownErr},
		},
		{
			name: "abort",
			stop: func(_ *testing.T, s Server) error { return s.Abort() },
			want: []error{abortErr},
		},
		{
			name: "canceled shutdown",
			stop: func(t *testing.T, s Server) error {
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				return s.Shutdown(ctx)
			},
			want: []error{context.Canceled, shutdownErr, abortErr},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := &testClosableHandler{
				shutdown: func(context.Context) error { return shutdownErr },
				abort:    func() error { return abortErr },
			}
			server, err := New(handler, log.New(io.Discard, "", 0))
			if err != nil {
				t.Fatal(err)
			}
			got := test.stop(t, server)
			for _, candidate := range []error{context.Canceled, shutdownErr, abortErr} {
				want := slices.Contains(test.want, candidate)
				if errors.Is(got, candidate) != want {
					t.Errorf("stop error = %v, want presence of %v: %t", got, candidate, want)
				}
			}
		})
	}
}

func TestShutdownWaiterCancellationKeepsListenerOpen(t *testing.T) {
	t.Run("primary context is active", func(t *testing.T) {
		checkShutdownWaiterCancellation(t, false)
	})
	t.Run("primary is aborting", func(t *testing.T) {
		checkShutdownWaiterCancellation(t, true)
	})
}

func checkShutdownWaiterCancellation(t *testing.T, cancelPrimary bool) {
	t.Helper()
	listener := newTestListener(t)
	guard, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	ctx, cancel := context.WithCancel(guard)
	defer cancel()
	started := make(chan struct{})
	abortStarted := make(chan struct{})
	release := make(chan struct{})
	handler := &testClosableHandler{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}),
		shutdown: func(context.Context) error {
			close(started)
			select {
			case <-release:
				return nil
			case <-guard.Done():
				return guard.Err()
			}
		},
		abort: func() error {
			close(abortStarted)
			select {
			case <-release:
				return nil
			case <-guard.Done():
				return guard.Err()
			}
		},
	}
	server, err := New(handler, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Abort() })
	serve := server.AsyncServe(listener)
	client := &http.Client{Timeout: time.Second}
	t.Cleanup(client.CloseIdleConnections)
	resp, err := client.Get("http://" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	stopped := make(chan error, 1)
	go func() { stopped <- server.Shutdown(ctx) }()
	select {
	case <-started:
	case <-guard.Done():
		t.Fatal("handler shutdown did not start")
	}
	if cancelPrimary {
		cancel()
		select {
		case <-abortStarted:
		case <-guard.Done():
			t.Fatal("handler abort did not start")
		}
	}

	waiter, cancelWaiter := context.WithCancel(t.Context())
	cancelWaiter()
	err = server.Shutdown(waiter)
	if !errors.Is(err, context.Canceled) || errors.Is(err, lifecycle.ErrShutdownInProgress) != !cancelPrimary {
		t.Errorf("waiter error = %v, want context.Canceled and presence of ErrShutdownInProgress: %t", err, !cancelPrimary)
	}
	conn, err := net.DialTimeout("tcp", listener.Addr().String(), time.Second)
	if err != nil {
		t.Errorf("listener closed before the first shutdown finished: %v", err)
	} else {
		conn.Close()
	}

	close(release)
	select {
	case err := <-stopped:
		if !errors.Is(err, ctx.Err()) {
			t.Errorf("first Shutdown() = %v, want %v", err, ctx.Err())
		}
	case <-guard.Done():
		t.Fatal("first shutdown did not finish")
	}
	if err, ok := readServeResult(t, serve); ok {
		t.Errorf("AsyncServe() sent %v during shutdown, want closed channel", err)
	}
}

func TestServerClosesListenerBeforeServeStarts(t *testing.T) {
	tests := []struct {
		name string
		stop func(Server, context.Context) error
	}{
		{name: "shutdown", stop: Server.Shutdown},
		{name: "abort", stop: func(s Server, _ context.Context) error { return s.Abort() }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			listener := newTestListener(t)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			started := make(chan struct{})
			release := make(chan struct{})
			server, err := New(http.NotFoundHandler(), log.New(io.Discard, "", 0),
				WithOnListening(func(net.Addr) {
					close(started)
					select {
					case <-release:
					case <-ctx.Done():
					}
				}),
			)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = server.Abort() })
			serve := server.AsyncServe(listener)
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("startup callback did not run")
			}

			if err := test.stop(server, ctx); err != nil {
				t.Fatalf("stop: %v", err)
			}
			conn, err := net.DialTimeout("tcp", listener.Addr().String(), time.Second)
			if err == nil {
				conn.Close()
				t.Error("stop left the listener open before Serve started")
			}

			close(release)
			if err, ok := readServeResult(t, serve); ok {
				t.Errorf("AsyncServe() sent %v during shutdown, want closed channel", err)
			}
		})
	}
}

func newTestListener(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

func readServeResult(t *testing.T, results <-chan error) (error, bool) {
	t.Helper()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	select {
	case err, ok := <-results:
		return err, ok
	case <-timeout.C:
		t.Fatal("timed out waiting for AsyncServe")
		return nil, false
	}
}
