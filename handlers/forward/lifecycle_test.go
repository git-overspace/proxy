package forward

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestForwardLifecycle(t *testing.T) {
	for _, method := range []struct {
		name string
		stop func(ForwardHandler) error
	}{
		{name: "Close", stop: ForwardHandler.Close},
		{name: "Shutdown", stop: func(h ForwardHandler) error {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return h.Shutdown(ctx)
		}},
	} {
		t.Run(method.name+"/idle connections", func(t *testing.T) {
			closed := make(chan struct{}, 2)
			peer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, "upstream response")
			}))
			peer.Config.ConnState = func(_ net.Conn, state http.ConnState) {
				if state == http.StateClosed {
					closed <- struct{}{}
				}
			}
			peer.Start()
			defer peer.Close()
			h := New(time.Second, 0, nil, nil)
			defer h.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			request := httptest.NewRequest(http.MethodGet, peer.URL, nil).WithContext(ctx)
			response := httptest.NewRecorder()
			h.ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				t.Fatalf("initial response status = %d, want 200", response.Code)
			}
			for range 2 {
				if err := method.stop(h); err != nil {
					t.Fatalf("%s: %v", method.name, err)
				}
			}
			select {
			case <-closed:
			case <-ctx.Done():
				t.Fatal("idle upstream connection was not closed")
			}
			response = httptest.NewRecorder()
			h.ServeHTTP(response, request)
			if response.Code != http.StatusOK || response.Body.String() != "upstream response" {
				t.Fatalf("response after cleanup = %d %q", response.Code, response.Body.String())
			}
		})

		t.Run(method.name+"/active request", func(t *testing.T) {
			started := make(chan struct{})
			release := make(chan struct{}, 1)
			canceled := make(chan struct{})
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(started)
				select {
				case <-release:
					io.WriteString(w, "upstream response")
				case <-r.Context().Done():
					close(canceled)
				}
			}))
			defer peer.Close()
			h := New(time.Second, 0, nil, nil)
			defer h.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			response := httptest.NewRecorder()
			done := make(chan struct{})
			go func() {
				defer close(done)
				h.ServeHTTP(response, httptest.NewRequest(http.MethodGet, peer.URL, nil).WithContext(ctx))
			}()
			defer func() {
				close(release)
				<-done
			}()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("upstream request did not start")
			}
			if err := method.stop(h); err != nil {
				t.Fatalf("%s: %v", method.name, err)
			}
			select {
			case <-canceled:
				t.Fatal("cleanup canceled the active upstream request")
			case <-done:
				t.Fatal("active request ended before the upstream response")
			default:
			}
			release <- struct{}{}
			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal("active request did not finish")
			}
			if response.Code != http.StatusOK || response.Body.String() != "upstream response" {
				t.Fatalf("active response after cleanup = %d %q", response.Code, response.Body.String())
			}
		})
	}
}

func TestWebSocketShutdown(t *testing.T) {
	ctx, h, client, reader, backendDone := openWebSocket(t)
	waiting, stopped := shutdownUpgrade(h, ctx)
	awaitUpgradeShutdown(t, ctx, waiting, stopped)

	// Штатный обмен продолжается, пока Shutdown ожидает закрытия сеанса.
	checkWebSocketEcho(t, client, reader)
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("Shutdown did not return after closing the session")
	}
	checkUpgradeBackendClosed(t, ctx, backendDone)
}

func TestWebSocketForcedClose(t *testing.T) {
	ctx, h, client, reader, backendDone := openWebSocket(t)
	expired, cancel := context.WithDeadline(ctx, time.Now())
	defer cancel()
	if err := h.Shutdown(expired); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown = %v, want DeadlineExceeded", err)
	}
	checkWebSocketEcho(t, client, reader)

	waiting, stopped := shutdownUpgrade(h, ctx)
	awaitUpgradeShutdown(t, ctx, waiting, stopped)
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := reader.ReadByte(); err != io.EOF {
		t.Fatalf("client read after Close = %v, want EOF", err)
	}
	checkUpgradeBackendClosed(t, ctx, backendDone)
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("concurrent Shutdown: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("Shutdown did not return after Close")
	}
}

type upgradeWaitContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (ctx *upgradeWaitContext) Done() <-chan struct{} {
	ctx.once.Do(func() { close(ctx.waiting) })
	return ctx.Context.Done()
}

func shutdownUpgrade(h ForwardHandler, ctx context.Context) (<-chan struct{}, <-chan error) {
	waiting := make(chan struct{})
	stopped := make(chan error, 1)
	go func() { stopped <- h.Shutdown(&upgradeWaitContext{Context: ctx, waiting: waiting}) }()
	return waiting, stopped
}

func awaitUpgradeShutdown(t *testing.T, ctx context.Context, waiting <-chan struct{}, stopped <-chan error) {
	t.Helper()
	select {
	case <-waiting:
	case err := <-stopped:
		t.Fatalf("Shutdown returned with an active session: %v", err)
	case <-ctx.Done():
		t.Fatal("Shutdown did not start waiting")
	}
}
