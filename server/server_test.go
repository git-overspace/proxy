package server

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestAsyncServeHandlesHTTPOnAllListeners(t *testing.T) {
	first := newTestListener(t)
	second := newTestListener(t)
	started := make(chan string, 2)
	notified := make(chan string, 2)
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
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
		if response.StatusCode != http.StatusNoContent {
			t.Errorf("status at %s = %d, want %d", listener.Addr(), response.StatusCode, http.StatusNoContent)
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
	server, err := New(http.NewServeMux(), log.New(io.Discard, "", 0))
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
