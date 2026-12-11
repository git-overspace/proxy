package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"git.overspace/proxy/handlers/config"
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
		{name: "HTTP2 GET", method: "GET", target: "http://localhost/", protoMajor: 2, status: 400},
		{name: "HTTP2 CONNECT", method: "CONNECT", target: "example.test:443", protoMajor: 2, status: 400},
	} {
		t.Run(tt.name, func(t *testing.T) {
			forward, connect := &recordingHandler{}, &recordingHandler{}
			h := &handler{handlerGroup: handlerGroup{forwardHandler: forward, connectHandler: connect}}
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
	h, err := New(config.HandlerConfig{ProxyURL: upstreamURL}, nil)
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
