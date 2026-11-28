package forward

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestForwardDialTimeout(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "upstream response")
	}))
	defer upstream.Close()
	proxyURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name        string
		dialTimeout time.Duration
		wantStatus  int
	}{
		{name: "expired dial timeout", dialTimeout: time.Nanosecond, wantStatus: http.StatusBadGateway},
		{name: "positive dial timeout", dialTimeout: time.Second, wantStatus: http.StatusOK},
		{name: "zero disables timeout", wantStatus: http.StatusOK},
		{name: "negative disables timeout", dialTimeout: -time.Second, wantStatus: http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			proxyHandler := New(tt.dialTimeout, 0, proxyURL)
			defer proxyHandler.Close()
			request := httptest.NewRequest(http.MethodGet, "http://example.test/resource", nil)
			request.RemoteAddr = "127.0.0.1:12345"
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			response := httptest.NewRecorder()
			proxyHandler.ServeHTTP(response, request.WithContext(ctx))
			if response.Code != tt.wantStatus {
				t.Fatalf("response status = %d, want %d", response.Code, tt.wantStatus)
			}
			if tt.wantStatus == http.StatusOK && response.Body.String() != "upstream response" {
				t.Fatalf("response body = %q, want upstream response", response.Body.String())
			}
		})
	}
}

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
			h := New(time.Second, 0, nil)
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
			h := New(time.Second, 0, nil)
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
