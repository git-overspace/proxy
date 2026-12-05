package proxy

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"syscall"
	"testing"
	"time"
)

func TestSelectiveHTTPResponses(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodConnect} {
		for _, tt := range []struct {
			name, host, defaultRule string
			rules                   map[string]string
			status                  int
		}{
			{name: "TLD", host: "www.aa.500.xx.com", rules: map[string]string{"com": "HTTP/451", "500.xx.com": "HTTP/404"}, status: 451},
			{name: "second level", host: "www.aa.500.xx.com", rules: map[string]string{"com": "HTTP/451", "xx.com": "HTTP/429"}, status: 429},
			{name: "third level", host: "www.aa.500.xx.com", rules: map[string]string{"com": "HTTP/451", "xx.com": "HTTP/429", "500.xx.com": "HTTP/404"}, status: 404},
			{name: "default without parent", host: "www.aa.500.xx.com", defaultRule: "HTTP/503", rules: map[string]string{"xx.com": "HTTP/429", "500.xx.com": "HTTP/404"}, status: 503},
			{name: "normalized", host: "WWW.XX.COM.", rules: map[string]string{"COM.": "HTTP/451", "XX.COM": "HTTP/429"}, status: 429},
			{name: "missing proxy", host: "example.com", rules: map[string]string{"com": "PROXY"}, status: 504},
			{name: "default missing proxy", host: "example.net", defaultRule: "PROXY", rules: map[string]string{"com": "HTTP/403"}, status: 504},
			{name: "network", host: "192.0.2.200", rules: map[string]string{"192.0.2.0/24": "HTTP/451", "192.0.2.128/25": "HTTP/429"}, status: 429},
		} {
			t.Run(method+"/"+tt.name, func(t *testing.T) {
				h, err := New(&Config{Rules: tt.rules, DefaultRule: tt.defaultRule}, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer h.Close()
				target := "http://" + tt.host + "/path"
				if method == http.MethodConnect {
					target = tt.host + ":443"
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest(method, target, nil))
				if w.Code != tt.status || w.Header().Get("Connection") != "close" {
					t.Fatalf("response = %d, %v; want %d and closed connection", w.Code, w.Header(), tt.status)
				}
			})
		}
	}
}

func TestSelectedForwardRoutes(t *testing.T) {
	endpoint := func(body string) *httptest.Server {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/resource" || r.URL.RawQuery != "q=value" {
				t.Errorf("request URL = %s", r.URL)
			}
			io.WriteString(w, body)
		}))
		t.Cleanup(server.Close)
		return server
	}
	origin, upstream, override := endpoint("direct"), endpoint("upstream"), endpoint("override")
	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(&Config{ProxyURL: upstreamURL, Rules: map[string]string{
		"com": "PROXY", "xx.com": "DIRECT", "500.xx.com": "PROXY=" + override.URL,
		"net": "DIRECT", "org": "PROXY=" + upstream.URL + "/ignored",
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	c := h.(*component)
	if len(c.resources) != 6 || c.routes["com"] != c.defaultRoute || c.routes["org"] != c.defaultRoute || c.routes["xx.com"] != c.routes["net"] {
		t.Fatal("routes did not share handlers for the same upstream")
	}
	for host, want := range map[string]string{
		"example.com": "upstream", "aa.xx.com": "direct", "www.aa.500.xx.com": "override", "example.test": "upstream",
	} {
		t.Run(host, func(t *testing.T) {
			// Маршрут проверяется отдельно: общий обработчик запрещает локальные адреса назначения.
			r := httptest.NewRequest(http.MethodGet, origin.URL+"/resource?q=value", nil).WithContext(t.Context())
			w := httptest.NewRecorder()
			c.selectRoute(host).forwardHandler.ServeHTTP(w, r)
			if w.Code != 200 || w.Body.String() != want {
				t.Fatalf("response = %d %q; want %q", w.Code, w.Body.String(), want)
			}
		})
	}
}

func TestSelectedConnectRoutes(t *testing.T) {
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "direct")
	}))
	defer target.Close()
	upstream, override := tunnelEndpoint(t, "upstream"), tunnelEndpoint(t, "override")
	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(&Config{ProxyURL: upstreamURL, Rules: map[string]string{
		"com": "PROXY", "xx.com": "DIRECT", "500.xx.com": "PROXY=" + override.URL,
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	c := h.(*component)
	for host, want := range map[string]string{"example.com": "upstream", "aa.xx.com": "direct", "500.xx.com": "override"} {
		t.Run(host, func(t *testing.T) {
			if want == "direct" {
				server := httptest.NewServer(c.selectRoute(host).connectHandler)
				defer server.Close()
				proxyURL, err := url.Parse(server.URL)
				if err != nil {
					t.Fatal(err)
				}
				transport := target.Client().Transport.(*http.Transport).Clone()
				transport.Proxy = http.ProxyURL(proxyURL)
				defer transport.CloseIdleConnections()
				response, err := (&http.Client{Transport: transport, Timeout: 3 * time.Second}).Get(target.URL)
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				body, err := io.ReadAll(response.Body)
				if err != nil || string(body) != want {
					t.Fatalf("direct tunnel = %q, %v", body, err)
				}
				return
			}
			server := httptest.NewServer(h)
			defer server.Close()
			conn, reader := connectClient(t, server.Listener.Addr().String(), host)
			if _, err := io.WriteString(conn, "ready\n"); err != nil {
				t.Fatal(err)
			}
			body, err := reader.ReadString('\n')
			if err != nil || body != want+"\n" {
				t.Fatalf("tunnel response = %q, %v; want %q", body, err, want)
			}
		})
	}
}

func TestDropResetsTCP(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodConnect} {
		t.Run(method, func(t *testing.T) {
			h, err := New(&Config{Rules: map[string]string{"com": "DROP"}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			server := httptest.NewServer(h)
			defer server.Close()
			conn, err := net.DialTimeout("tcp", server.Listener.Addr().String(), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(3 * time.Second))
			target := "http://example.com/"
			if method == http.MethodConnect {
				target = "example.com:443"
			}
			if _, err := io.WriteString(conn, method+" "+target+" HTTP/1.1\r\nHost: example.com\r\n\r\n"); err != nil {
				t.Fatal(err)
			}
			var data [1]byte
			if n, err := conn.Read(data[:]); n != 0 || !errors.Is(err, syscall.ECONNRESET) {
				t.Fatalf("DROP read = %d, %v; want TCP reset without an HTTP response", n, err)
			}
		})
	}
}

func TestRejectedConnectionCloses(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodConnect} {
		t.Run(method, func(t *testing.T) {
			h, err := New(&Config{Rules: map[string]string{"com": "HTTP/451"}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			server := httptest.NewServer(h)
			defer server.Close()
			conn, err := net.DialTimeout("tcp", server.Listener.Addr().String(), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(3 * time.Second))
			target := "http://example.com/"
			if method == http.MethodConnect {
				target = "example.com:443"
			}
			if _, err := io.WriteString(conn, method+" "+target+" HTTP/1.1\r\nHost: example.com\r\n\r\n"); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(conn)
			response, err := http.ReadResponse(reader, &http.Request{Method: method})
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(response.Body)
			response.Body.Close()
			if err != nil || response.StatusCode != 451 || !response.Close || string(body) != "Unavailable For Legal Reasons\n" {
				t.Fatalf("rejection = %v, %q, %v", response, body, err)
			}
			if _, err := reader.ReadByte(); err != io.EOF {
				t.Fatalf("read after rejection = %v; want EOF", err)
			}
		})
	}
}

func TestCustomSelector(t *testing.T) {
	s := &fixedSelector{key: "com"}
	h, err := New(&Config{Selector: s, DefaultRule: "HTTP/503", Rules: map[string]string{"com": "HTTP/451"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for _, key := range []string{"com", ""} {
		s.key = key
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://WWW.EXAMPLE.NET.:8080/path", nil))
		want := 451
		if key == "" {
			want = 503
		}
		if w.Code != want || s.host != "www.example.net" {
			t.Fatalf("custom selector response = %d, host = %q", w.Code, s.host)
		}
	}
}

func TestSelectiveTunnelLifecycle(t *testing.T) {
	for _, operation := range []string{"close", "shutdown"} {
		t.Run(operation, func(t *testing.T) {
			first, second := tunnelEndpoint(t, "first"), tunnelEndpoint(t, "second")
			firstURL, err := url.Parse(first.URL)
			if err != nil {
				t.Fatal(err)
			}
			h, err := New(&Config{ProxyURL: firstURL, Rules: map[string]string{"com": "PROXY", "net": "PROXY=" + second.URL}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			server := httptest.NewServer(h)
			defer server.Close()
			var clients []net.Conn
			var readers []*bufio.Reader
			for _, host := range []string{"example.com", "example.net"} {
				conn, reader := connectClient(t, server.Listener.Addr().String(), host)
				clients = append(clients, conn)
				readers = append(readers, reader)
				if _, err := io.WriteString(conn, "ready\n"); err != nil {
					t.Fatal(err)
				}
				if _, err := reader.ReadString('\n'); err != nil {
					t.Fatal(err)
				}
			}
			if operation == "shutdown" {
				for _, client := range clients {
					if err := client.(*net.TCPConn).CloseWrite(); err != nil {
						t.Fatal(err)
					}
				}
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				if err := h.Shutdown(ctx); err != nil {
					t.Fatal(err)
				}
			} else if err := h.Close(); err != nil {
				t.Fatal(err)
			}
			for _, reader := range readers {
				if body, err := io.ReadAll(reader); err != nil || len(body) != 0 {
					t.Fatalf("tunnel after stop = %q, %v; want EOF", body, err)
				}
			}
		})
	}
}

func tunnelEndpoint(t *testing.T, name string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			return
		}
		for {
			if _, err := rw.ReadString('\n'); err != nil {
				return
			}
			if _, err := io.WriteString(conn, name+"\n"); err != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func connectClient(t *testing.T, address, host string) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.WriteString(conn, "CONNECT "+host+":443 HTTP/1.1\r\nHost: "+host+":443\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil || response.StatusCode != 200 {
		t.Fatalf("CONNECT response = %v, %v", response, err)
	}
	return conn, reader
}
