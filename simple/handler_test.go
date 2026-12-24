package simple

import (
	"bufio"
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

type recordingHandler struct {
	calls int
}

func (h *recordingHandler) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	h.calls++
	w.WriteHeader(http.StatusAccepted)
}

func (*recordingHandler) Abort() error                   { return nil }
func (*recordingHandler) Shutdown(context.Context) error { return nil }
func (*recordingHandler) Done() <-chan error             { return nil }

func TestServeHTTPRouting(t *testing.T) {
	for _, tt := range []struct {
		name, method, target string
		protoMajor           int
		status               int
		forward, connect     int
	}{
		{name: "absolute HTTP URL", method: "GET", target: "http://example.test/path", protoMajor: 1, status: 202, forward: 1},
		{name: "absolute POST", method: "POST", target: "http://example.test/path", protoMajor: 1, status: 202, forward: 1},
		{name: "CONNECT", method: "CONNECT", target: "example.test:443", protoMajor: 1, status: 202, connect: 1},
		{name: "origin form", method: "GET", target: "/path", protoMajor: 1, status: 403},
		{name: "scheme relative URL", method: "GET", target: "//example.test/path", protoMajor: 1, status: 403},
		{name: "localhost", method: "GET", target: "http://LOCALHOST.:80/", protoMajor: 1, status: 403},
		{name: "loopback CONNECT", method: "CONNECT", target: "127.0.0.1:443", protoMajor: 1, status: 403},
		{name: "IPv6 loopback", method: "GET", target: "http://[::1]:80/", protoMajor: 1, status: 403},
		{name: "unspecified", method: "GET", target: "http://0.0.0.0:80/", protoMajor: 1, status: 403},
		{name: "HTTP2 GET", method: "GET", target: "http://localhost/", protoMajor: 2, status: 400},
		{name: "HTTP2 CONNECT", method: "CONNECT", target: "example.test:443", protoMajor: 2, status: 400},
	} {
		t.Run(tt.name, func(t *testing.T) {
			forward, connect := &recordingHandler{}, &recordingHandler{}
			h := &handler{forwardHandler: forward, connectHandler: connect}
			r := httptest.NewRequest(tt.method, tt.target, nil)
			if tt.name == "scheme relative URL" {
				r.URL = &url.URL{Host: "example.test", Path: "/path"}
			}
			r.ProtoMajor = tt.protoMajor
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tt.status || forward.calls != tt.forward || connect.calls != tt.connect {
				t.Fatalf("routing = status %d, forward %d, connect %d; want %d, %d, %d", w.Code, forward.calls, connect.calls, tt.status, tt.forward, tt.connect)
			}
		})
	}
}

func TestHandlerForwardsThroughUpstream(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.IsAbs() || r.URL.Host != "example.test" || r.URL.RequestURI() != "/resource?q=value" {
			t.Errorf("upstream request = %s", r.URL)
		}
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte("upstream response"))
	}))
	defer upstream.Close()
	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(&Config{ProxyURL: upstreamURL}, log.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Abort()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "http://example.test/resource?q=value", nil))
	if w.Code != http.StatusCreated || w.Body.String() != "upstream response" {
		t.Fatalf("response = %d %q", w.Code, w.Body.String())
	}
	if err := h.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "http://example.test/resource?q=value", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("response after Shutdown = %d, want 503", w.Code)
	}
}

func TestHandlerTunnelsThroughUpstream(t *testing.T) {
	const target = "example.test:443"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != target {
			t.Errorf("upstream request = %s %s, want CONNECT %s", r.Method, r.Host, target)
			http.Error(w, "unexpected connection request", http.StatusBadRequest)
			return
		}
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Errorf("upstream Hijack: %v", err)
			return
		}
		defer conn.Close()
		if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Errorf("upstream deadline: %v", err)
			return
		}
		if _, err := rw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			t.Errorf("write upstream response: %v", err)
			return
		}
		if err := rw.Flush(); err != nil {
			t.Errorf("flush upstream response: %v", err)
			return
		}
		var payload [4]byte
		if _, err := io.ReadFull(rw, payload[:]); err != nil || string(payload[:]) != "ping" {
			t.Errorf("upstream data = %q, error = %v; want ping", payload, err)
			return
		}
		if _, err := io.WriteString(conn, "pong"); err != nil {
			t.Errorf("write upstream data: %v", err)
		}
	}))
	defer upstream.Close()
	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(&Config{ProxyURL: upstreamURL, DialTimeout: 2 * time.Second}, log.Default())
	if err != nil {
		t.Fatal(err)
	}
	frontend := httptest.NewServer(h)
	defer frontend.Close()
	defer h.Abort()
	conn, err := net.DialTimeout("tcp", frontend.Listener.Addr().String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT status = %d, want 200", response.StatusCode)
	}
	if _, err := io.WriteString(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	var payload [4]byte
	if _, err := io.ReadFull(reader, payload[:]); err != nil || string(payload[:]) != "pong" {
		t.Fatalf("tunnel data = %q, error = %v; want pong", payload, err)
	}
}
