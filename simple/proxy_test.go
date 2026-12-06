package simple

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"git.overspace/proxy"
)

type recordingHandler struct {
	calls int
}

func (h *recordingHandler) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	h.calls++
	w.WriteHeader(http.StatusAccepted)
}

func (*recordingHandler) Close() error                   { return nil }
func (*recordingHandler) Shutdown(context.Context) error { return nil }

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
		{name: "HTTP2 before local check", method: "GET", target: "http://localhost/", protoMajor: 2, status: 400},
		{name: "HTTP2 CONNECT", method: "CONNECT", target: "example.test:443", protoMajor: 2, status: 400},
	} {
		t.Run(tt.name, func(t *testing.T) {
			forward, connect := &recordingHandler{}, &recordingHandler{}
			h := &component{handlerGroup: handlerGroup{forwardHandler: forward, connectHandler: connect}}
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

func TestProxyForwardsThroughUpstream(t *testing.T) {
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
	h, err := Proxy(testConfig{ProxyURL: upstreamURL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://example.test/resource?q=value", nil).WithContext(t.Context()))
	if w.Code != http.StatusCreated || w.Body.String() != "upstream response" {
		t.Fatalf("response = %d %q", w.Code, w.Body.String())
	}
}

func TestProxyTunnelsThroughUpstream(t *testing.T) {
	const target = "example.test:443"
	const payload = "tunnel payload"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != target {
			t.Errorf("upstream request = %s %s, want CONNECT %s", r.Method, r.Host, target)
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
	defer upstream.Close()
	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := proxy.New(Proxy, testConfig{ProxyURL: upstreamURL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveDone := srv.AsyncServe(listener)
	t.Cleanup(func() {
		select {
		case err := <-serveDone:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("proxy server did not stop")
		}
	})
	client, err := net.DialTimeout("tcp", listener.Addr().String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	client.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(client, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(client)
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT status = %s, want 200", response.Status)
	}
	if _, err := io.WriteString(client, payload); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(reader, got); err != nil || string(got) != payload {
		t.Fatalf("tunnel read = %q, %v; want %q", got, err, payload)
	}
}
