package selective

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"git.overspace/proxy"
)

type testConfig proxy.SelectiveConfig

func (c testConfig) SelectiveConfig() proxy.SelectiveConfig { return proxy.SelectiveConfig(c) }
func (testConfig) SimpleConfig() proxy.SimpleConfig         { return proxy.SimpleConfig{} }

func TestProxyRequestPolicy(t *testing.T) {
	h, err := Proxy(testConfig{Rules: map[string]string{
		"*":                "HTTP/451",
		"example.test":     "DIRECT",
		"api.example.test": "HTTP/429",
		"localhost":        "HTTP/404",
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	// Проверяем выбор прямого маршрута без исходящих подключений.
	h.(*component).routes[nil] = route{
		connectHandler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusAccepted)
		}),
		forwardHandler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
		}),
	}
	for _, tt := range []struct {
		name, method, target string
		proto, status        int
	}{
		{"direct HTTP", "GET", "http://example.test/", 1, 201},
		{"direct CONNECT", "CONNECT", "example.test:443", 1, 202},
		{"domain override", "GET", "http://foo.api.example.test/", 1, 429},
		{"default HTTP action", "GET", "http://elsewhere.test/", 1, 451},
		{"default CONNECT action", "CONNECT", "elsewhere.test:443", 1, 451},
		{"origin form", "GET", "/resource", 1, 403},
		{"localhost before rule", "GET", "http://LOCALHOST.:80/", 1, 403},
		{"loopback CONNECT", "CONNECT", "127.0.0.1:443", 1, 403},
		{"unsupported protocol", "GET", "http://example.test/", 2, 400},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(tt.method, tt.target, nil)
			req.ProtoMajor = tt.proto
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != tt.status {
				t.Errorf("status = %d, want %d", w.Code, tt.status)
			}
		})
	}
}

func TestProxyDefaultsToDirect(t *testing.T) {
	for name, rules := range map[string]map[string]string{
		"without rules":    nil,
		"empty rules":      {},
		"without wildcard": {"192.0.2.0/24": "HTTP/403"},
	} {
		t.Run(name, func(t *testing.T) {
			h, err := Proxy(testConfig{Rules: rules}, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { h.Close() })
			h.(*component).routes[nil] = route{forwardHandler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://unmatched.test/", nil))
			if w.Code != http.StatusNoContent {
				t.Errorf("status = %d, want %d from the direct route", w.Code, http.StatusNoContent)
			}
		})
	}
}

func TestProxyRejectsInvalidConfiguration(t *testing.T) {
	factoryErr := errors.New("cannot create selector")
	for _, tt := range []struct {
		name, diagnostic string
		config           testConfig
		options          []proxy.Option
	}{
		{"default rule", "default rule:", testConfig{Rules: map[string]string{"*": "INVALID"}}, nil},
		{"empty default rule", "default rule:", testConfig{Rules: map[string]string{"*": ""}}, nil},
		{"unsupported default upstream", "unsupported proxy scheme", testConfig{Rules: map[string]string{"*": "PROXY=socks4://proxy.test:1080"}}, nil},
		{"domain rule", "selector:", testConfig{Rules: map[string]string{"*.example.test": "DIRECT"}}, nil},
		{"custom selector", factoryErr.Error(), testConfig{Rules: map[string]string{}}, []proxy.Option{
			WithSelector(func(map[string]string) (Selector, error) { return nil, factoryErr }),
		}},
		{"unsupported custom upstream", "selector upstream: unsupported proxy scheme", testConfig{}, []proxy.Option{
			WithSelector(func(map[string]string) (Selector, error) {
				return fixedUpstreamSelector{&url.URL{Scheme: "socks4", Host: "proxy.test:1080"}}, nil
			}),
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, err := Proxy(tt.config, nil, tt.options...)
			if h != nil || err == nil || !strings.Contains(err.Error(), tt.diagnostic) {
				t.Fatalf("Proxy() = %v, %v; want error containing %q", h, err, tt.diagnostic)
			}
		})
	}
}

type fixedUpstreamSelector struct{ url *url.URL }

func (s fixedUpstreamSelector) SelectFor(string) Rule {
	return Rule{Decision: Upstream, Payload: s.url}
}

func (s fixedUpstreamSelector) Upstreams() []*url.URL { return []*url.URL{s.url} }

func TestProxyPreservesCustomUpstreamKey(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer upstream.Close()
	key := &url.URL{Host: upstream.Listener.Addr().String()}
	h, err := Proxy(testConfig{}, nil, WithSelector(func(map[string]string) (Selector, error) {
		return fixedUpstreamSelector{key}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://example.test/", nil))
	if w.Code != http.StatusAccepted {
		t.Fatalf("custom upstream returned %d, want %d", w.Code, http.StatusAccepted)
	}
	if key.Scheme != "" {
		t.Fatal("proxy changed selector's URL")
	}
}

func TestProxyUpstreams(t *testing.T) {
	const target = "192.0.2.10:443"
	const payload = "tunneled data"
	forward := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.IsAbs() || r.URL.Host != "fallback.test" || r.URL.RequestURI() != "/data?q=1" {
			t.Errorf("forwarded target = %s", r.URL)
		}
		io.WriteString(w, "default upstream")
	}))
	defer forward.Close()

	tunnel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != target {
			t.Errorf("tunneled request = %s %s, want CONNECT %s", r.Method, r.Host, target)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			t.Error(err)
			return
		}
		if _, err := io.CopyN(conn, rw.Reader, int64(len(payload))); err != nil {
			t.Error(err)
		}
	}))
	defer tunnel.Close()

	h, err := Proxy(testConfig{
		Rules: map[string]string{
			"*":             "PROXY=" + forward.URL,
			"192.0.2.10/32": "PROXY=" + tunnel.URL,
			"192.0.2.20/32": "RESET",
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	// Не обращаемся к DNS, если действие по умолчанию ошибочно стало DIRECT.
	c := h.(*component)
	direct := c.routes[nil]
	direct.forwardHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})
	c.routes[nil] = direct
	server := httptest.NewServer(h)
	defer server.Close()

	proxyURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	t.Run("default HTTP upstream", func(t *testing.T) {
		response, err := client.Get("http://fallback.test/data?q=1")
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != http.StatusOK || string(body) != "default upstream" {
			t.Fatalf("HTTP response = %s %q, read error %v", response.Status, body, err)
		}
	})

	t.Run("explicit CONNECT upstream", func(t *testing.T) {
		conn, err := net.DialTimeout("tcp", server.Listener.Addr().String(), 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.WriteString(conn, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		reader := bufio.NewReader(conn)
		response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("CONNECT response = %s", response.Status)
		}
		if _, err := io.WriteString(conn, payload); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(payload))
		if _, err := io.ReadFull(reader, got); err != nil || string(got) != payload {
			t.Fatalf("tunnel read = %q, %v; want %q", got, err, payload)
		}
	})

	if response, err := client.Get("http://192.0.2.20/"); err == nil {
		response.Body.Close()
		t.Fatalf("RESET returned HTTP %d", response.StatusCode)
	} else if err, ok := err.(net.Error); ok && err.Timeout() {
		t.Fatalf("RESET did not close the connection: %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := h.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}
