package forward

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"git.overspace/proxy"
)

func TestDoneConcurrentWithAbort(t *testing.T) {
	h := New(0, 0, nil, log.New(io.Discard, "", 0))
	initial := h.Done()
	select {
	case <-initial:
		t.Fatal("Done() closed before Abort")
	default:
	}
	stopped := make(chan error, 1)
	go func() { stopped <- h.Abort() }()
	done := h.Done()
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if done == nil || done != initial || done != h.Done() {
		t.Error("Done() must return the same non-nil channel during and after Abort")
	}
	select {
	case <-done:
	default:
		t.Error("Done() is still open after Abort")
	}
}

func TestForwardLifecycle(t *testing.T) {
	for _, method := range []struct {
		name     string
		stop     func(proxy.Handler) error
		graceful bool
	}{
		{name: "abort", stop: proxy.Handler.Abort},
		{name: "canceled context", stop: shutdownWithCanceledContext},
		{name: "graceful", graceful: true, stop: func(h proxy.Handler) error {
			return h.Shutdown(t.Context())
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
			h := New(time.Second, 0, nil, log.Default())
			defer h.Abort()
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
			if response.Code != http.StatusServiceUnavailable {
				t.Fatalf("response after stop = %d, want 503", response.Code)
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
			h := New(time.Second, 0, nil, log.Default())
			defer h.Abort()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			requestCtx, cancelRequest := context.WithCancel(t.Context())
			response := httptest.NewRecorder()
			done := make(chan struct{})
			go func() {
				defer close(done)
				h.ServeHTTP(response, httptest.NewRequestWithContext(requestCtx, http.MethodGet, peer.URL, nil))
			}()
			defer func() {
				cancelRequest()
				close(release)
				<-done
			}()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("upstream request did not start")
			}
			if method.graceful {
				waiting, stopped := shutdownForward(h, ctx)
				awaitForwardShutdown(t, ctx, waiting, stopped)
				select {
				case <-h.Done():
				default:
					t.Error("Done() is still open after shutdown started")
				}
				release <- struct{}{}
				select {
				case err := <-stopped:
					if err != nil {
						t.Fatalf("Shutdown: %v", err)
					}
				case <-ctx.Done():
					t.Fatal("Shutdown did not return after the request finished")
				}
			} else {
				method.stop(h)
				select {
				case <-canceled:
				case <-ctx.Done():
					t.Fatal("stop did not cancel the active upstream request")
				}
			}
			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal("active request did not finish")
			}
			if method.graceful && (response.Code != http.StatusOK || response.Body.String() != "upstream response") {
				t.Fatalf("active response after Shutdown = %d %q", response.Code, response.Body.String())
			}
		})
	}
}

func TestWebSocketShutdown(t *testing.T) {
	ctx, h, client, reader, backendDone := openWebSocket(t)
	waiting, stopped := shutdownForward(h, ctx)
	awaitForwardShutdown(t, ctx, waiting, stopped)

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

func TestWebSocketForcedStop(t *testing.T) {
	for _, method := range []struct {
		name string
		stop func(proxy.Handler) error
		want error
	}{
		{name: "abort", stop: proxy.Handler.Abort},
		{name: "canceled context", stop: shutdownWithCanceledContext, want: context.Canceled},
		{
			name: "expired deadline",
			stop: func(h proxy.Handler) error {
				ctx, cancel := context.WithDeadline(t.Context(), time.Now())
				defer cancel()
				return h.Shutdown(ctx)
			},
			want: context.DeadlineExceeded,
		},
	} {
		t.Run(method.name, func(t *testing.T) {
			ctx, h, client, reader, backendDone := openWebSocket(t)
			waiting, stopped := shutdownForward(h, ctx)
			awaitForwardShutdown(t, ctx, waiting, stopped)
			checkWebSocketEcho(t, client, reader)
			if err := method.stop(h); !errors.Is(err, method.want) {
				t.Fatalf("stop = %v, want %v", err, method.want)
			}
			if _, err := reader.ReadByte(); err != io.EOF {
				t.Fatalf("client read after stop = %v, want EOF", err)
			}
			checkUpgradeBackendClosed(t, ctx, backendDone)
			select {
			case err := <-stopped:
				if err != nil {
					t.Fatalf("concurrent Shutdown: %v", err)
				}
			case <-ctx.Done():
				t.Fatal("graceful Shutdown did not return after forceful stop")
			}
		})
	}
}

type shutdownWaitContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (ctx *shutdownWaitContext) Done() <-chan struct{} {
	ctx.once.Do(func() { close(ctx.waiting) })
	return ctx.Context.Done()
}

func shutdownForward(h proxy.Handler, ctx context.Context) (<-chan struct{}, <-chan error) {
	waiting := make(chan struct{})
	stopped := make(chan error, 1)
	go func() { stopped <- h.Shutdown(&shutdownWaitContext{Context: ctx, waiting: waiting}) }()
	return waiting, stopped
}

func awaitForwardShutdown(t *testing.T, ctx context.Context, waiting <-chan struct{}, stopped <-chan error) {
	t.Helper()
	select {
	case <-waiting:
	case err := <-stopped:
		t.Fatalf("Shutdown returned with an active request: %v", err)
	case <-ctx.Done():
		t.Fatal("Shutdown did not start waiting")
	}
}
