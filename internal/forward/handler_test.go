package forward

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestForwardHTTP(t *testing.T) {
	for _, upstream := range []bool{false, true} {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodHead} {
			t.Run(fmt.Sprintf("upstream=%t/%s", upstream, method), func(t *testing.T) {
				const query = "keep=one;two&encoded=%2F&repeated=a&repeated=b"
				seen := make(chan *http.Request, 1)
				seenBody := make(chan string, 1)
				peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Errorf("read forwarded body: %v", err)
					}
					seen <- r.Clone(r.Context())
					seenBody <- string(body)
					w.Header().Set("X-Upstream", "response header")
					w.Header().Set("Trailer", "X-Result")
					w.WriteHeader(http.StatusAccepted)
					io.WriteString(w, "response body")
					w.Header().Set("X-Result", "complete")
				}))
				defer peer.Close()
				var proxyURL *url.URL
				target := peer.URL + "/resource?" + query
				if upstream {
					var err error
					proxyURL, err = url.Parse(peer.URL)
					if err != nil {
						t.Fatal(err)
					}
					proxyURL.User = url.UserPassword("upstream-user", "upstream-password")
					target = "http://example.test/resource?" + query
				}
				proxyHandler := New(time.Second, 30*time.Second, proxyURL, nil)
				defer proxyHandler.Close()
				var body io.Reader
				if method == http.MethodPost {
					body = strings.NewReader("request body")
				}
				r := httptest.NewRequest(method, target, body)
				r.Host = "unrelated.test"
				r.Header.Set("Connection", "keep-alive, X-Hop")
				r.Header.Set("X-Hop", "must be removed")
				r.Header.Set("Proxy-Authorization", "Basic client-credentials")
				r.Header.Set("X-Forwarded-For", "192.0.2.1")
				r.Header.Set("X-Forwarded-Host", "untrusted.test")
				r.Header.Set("X-Forwarded-Proto", "https")
				r.Header.Set("X-Request", "request header")
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				w := httptest.NewRecorder()
				proxyHandler.ServeHTTP(w, r.WithContext(ctx))
				if w.Code != http.StatusAccepted || w.Header().Get("X-Upstream") != "response header" {
					t.Fatalf("forwarded response = %d, headers %v", w.Code, w.Header())
				}
				wantBody := "response body"
				if method == http.MethodHead {
					wantBody = ""
				}
				if w.Body.String() != wantBody {
					t.Errorf("response body = %q, want %q", w.Body.String(), wantBody)
				}
				if method != http.MethodHead && w.Result().Trailer.Get("X-Result") != "complete" {
					t.Errorf("response trailer = %v", w.Result().Trailer)
				}
				got := <-seen
				if got.Method != method || got.Host != r.URL.Host || got.URL.Path != "/resource" || got.URL.RawQuery != query {
					t.Errorf("forwarded request = %s %s, host %q", got.Method, got.URL, got.Host)
				}
				if got.URL.IsAbs() != upstream {
					t.Errorf("absolute request URL = %t, want %t", got.URL.IsAbs(), upstream)
				}
				for _, key := range []string{"Connection", "X-Hop", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
					if got.Header.Get(key) != "" {
						t.Errorf("unexpected forwarded header %s: %q", key, got.Header.Get(key))
					}
				}
				if got.Header.Get("X-Request") != "request header" {
					t.Error("request header was lost")
				}
				wantAuth := ""
				if upstream {
					auth := &http.Request{Header: make(http.Header)}
					auth.SetBasicAuth("upstream-user", "upstream-password")
					wantAuth = auth.Header.Get("Authorization")
				}
				if got.Header.Get("Proxy-Authorization") != wantAuth {
					t.Errorf("proxy authorization = %q, want %q", got.Header.Get("Proxy-Authorization"), wantAuth)
				}
				wantRequestBody := ""
				if method == http.MethodPost {
					wantRequestBody = "request body"
				}
				if gotBody := <-seenBody; gotBody != wantRequestBody {
					t.Errorf("request body = %q, want %q", gotBody, wantRequestBody)
				}
			})
		}
	}
}

func TestForwardTransportError(t *testing.T) {
	h := New(time.Second, 30*time.Second, nil, nil).(*component)
	defer h.Close()
	h.Transport = roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("upstream unavailable")
	})
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "http://example.test/", nil)
	r.RemoteAddr = "127.0.0.1:1234"
	h.ServeHTTP(w, r)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("transport error status = %d, want 502", w.Code)
	}
}

func TestForwardRejectsUnsupportedProtocols(t *testing.T) {
	for _, tt := range []struct {
		name         string
		target       string
		major, minor int
		upgrade      string
	}{
		{name: "HTTPS target", target: "https://example.test/", major: 1, minor: 1},
		{name: "HTTP/2 request", target: "http://example.test/", major: 2},
		{name: "h2c upgrade", target: "http://example.test/", major: 1, minor: 1, upgrade: "h2c"},
		{name: "HTTP/1.0 WebSocket", target: "http://example.test/", major: 1, upgrade: "websocket"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := New(time.Second, 0, nil, nil).(*component)
			defer h.Close()
			h.Transport = roundTripperFunc(func(*http.Request) (*http.Response, error) {
				t.Error("unsupported request reached the outbound transport")
				return nil, errors.New("unexpected request")
			})
			r := httptest.NewRequest(http.MethodGet, tt.target, nil)
			r.Proto = fmt.Sprintf("HTTP/%d.%d", tt.major, tt.minor)
			r.ProtoMajor, r.ProtoMinor = tt.major, tt.minor
			if tt.upgrade != "" {
				r.Header.Set("Connection", "Upgrade")
				r.Header.Set("Upgrade", tt.upgrade)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusBadRequest {
				t.Errorf("response status = %d, want 400", w.Code)
			}
		})
	}
}
