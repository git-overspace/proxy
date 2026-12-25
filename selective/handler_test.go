package selective_test

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"git.overspace/proxy"
	"git.overspace/proxy/selective"
	"git.overspace/proxy/selective/rules"
	"git.overspace/proxy/selective/selector"
)

func TestServeHTTPAppliesConfiguredRules(t *testing.T) {
	cfg := &selective.Config{Rules: map[string]string{
		"example.test": "HTTP/451",
		"192.0.2.0/24": "HTTP/429",
		"*":            "HTTP/503",
	}}
	h, err := selective.New(selective.DefaultSelector, cfg, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Abort()

	for _, tt := range []struct {
		method, target string
		status         int
	}{
		{http.MethodGet, "http://api.example.test/resource", http.StatusUnavailableForLegalReasons},
		{http.MethodConnect, "192.0.2.10:443", http.StatusTooManyRequests},
		{http.MethodGet, "http://unmatched.test/", http.StatusServiceUnavailable},
		{http.MethodGet, "http://localhost/", http.StatusForbidden},
	} {
		t.Run(tt.target, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(tt.method, tt.target, nil))
			if w.Code != tt.status {
				t.Errorf("%s %s: got status %d, want %d", tt.method, tt.target, w.Code, tt.status)
			}
		})
	}
	if err := h.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://api.example.test/resource", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("response after Shutdown = %d, want %d", w.Code, http.StatusServiceUnavailable)
	}
}

func TestServeHTTPForwardsThroughSelectedUpstream(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.String() != "http://example.test/resource?q=1" {
			t.Errorf("upstream request URL = %q", r.URL)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer upstream.Close()

	cfg := &selective.Config{Rules: map[string]string{
		"example.test": "PROXY=" + upstream.URL,
		"*":            "HTTP/403",
	}}
	h, err := selective.New(selective.DefaultSelector, cfg, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Abort()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "http://example.test/resource?q=1", nil))
	if w.Code != http.StatusAccepted {
		t.Errorf("response = %d, want %d", w.Code, http.StatusAccepted)
	}
}

func TestServeHTTPUsesProvidedSelector(t *testing.T) {
	custom, err := selector.New(map[string]string{"example.test": "HTTP/429"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &selective.Config{Rules: map[string]string{"example.test": "UNKNOWN"}}
	h, err := selective.New(custom, cfg, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Abort() })

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://example.test/", nil))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("response = %d, want %d from provided selector", w.Code, http.StatusTooManyRequests)
	}
}

type waitingSelector struct {
	rules.Selector
	started chan<- struct{}
	resume  <-chan struct{}
}

func (s waitingSelector) SelectFor(string) rules.Rule {
	close(s.started)
	<-s.resume
	return rules.Rule{Decision: rules.Direct}
}

func TestServeHTTPRejectsRouteSelectedAfterStop(t *testing.T) {
	for _, stop := range []struct {
		name string
		call func(proxy.Handler, context.Context) error
	}{
		{"Shutdown", proxy.Handler.Shutdown},
		{"Abort", func(h proxy.Handler, _ context.Context) error { return h.Abort() }},
	} {
		t.Run(stop.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				selectionCtx, resume := context.WithCancel(t.Context())
				defer resume()
				started := make(chan struct{})
				selected := waitingSelector{started: started, resume: selectionCtx.Done()}
				h, err := selective.New(selected, &selective.Config{}, log.New(io.Discard, "", 0))
				if err != nil {
					t.Fatal(err)
				}
				response := httptest.NewRecorder()
				request := httptest.NewRequest(http.MethodConnect, "example.test:443", nil)
				served := make(chan struct{})
				go func() {
					defer close(served)
					h.ServeHTTP(response, request)
				}()
				synctest.Wait()
				select {
				case <-started:
				default:
					t.Fatal("request did not reach the selector")
				}
				if err := stop.call(h, t.Context()); err != nil {
					t.Fatal(err)
				}
				resume()
				<-served
				if response.Code != http.StatusServiceUnavailable {
					t.Errorf("response after %s = %d, want %d", stop.name, response.Code, http.StatusServiceUnavailable)
				}
			})
		})
	}
}
