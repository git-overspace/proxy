package forward

import (
	"context"
	"errors"
	"io"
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
			proxyHandler := New(tt.dialTimeout, 0, proxyURL, nil)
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

func TestForwardUsesConfiguredProxyURL(t *testing.T) {
	proxyURL := &url.URL{Scheme: "socks5", Host: "example.test:1080"}
	h := New(time.Second, 0, proxyURL, nil).(*component)
	defer h.Close()
	r := httptest.NewRequest(http.MethodGet, "http://example.test/", nil)
	if got, err := h.transport.Proxy(r); err != nil || got != proxyURL {
		t.Errorf("Proxy(request) = %v, %v; want %v, nil", got, err, proxyURL)
	}
}

func TestNewWithCustomDefaultTransport(t *testing.T) {
	previous := http.DefaultTransport
	http.DefaultTransport = roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("custom default transport must not be used")
	})
	t.Cleanup(func() { http.DefaultTransport = previous })
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer peer.Close()
	h := New(time.Second, 30*time.Second, nil, nil).(*component)
	defer h.Close()
	if got := h.transport.IdleConnTimeout; got != 90*time.Second {
		t.Fatalf("IdleConnTimeout = %v, want 90s", got)
	}
	if p := h.transport.Protocols; !p.HTTP1() || p.HTTP2() || p.UnencryptedHTTP2() {
		t.Fatalf("transport protocols = %v, want HTTP/1 only", p)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, peer.URL, nil))
	if w.Code != http.StatusAccepted {
		t.Fatalf("forwarded response = %d, want %d", w.Code, http.StatusAccepted)
	}
}

func TestHTTPProxyEnvironment(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://environment-proxy.test:3128")
	t.Setenv("HTTPS_PROXY", "http://environment-proxy.test:3128")
	t.Setenv("NO_PROXY", "")
	proxyHandler := New(time.Second, 30*time.Second, nil, nil)
	defer proxyHandler.Close()
	transport := proxyHandler.(*component).transport
	request := httptest.NewRequest(http.MethodGet, "http://example.test/", nil)
	got, err := transport.Proxy(request)
	if err != nil || got != nil {
		t.Fatalf("proxy = %v, %v, want nil, nil despite environment", got, err)
	}
}
