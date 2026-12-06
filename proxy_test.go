package proxy_test

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"git.overspace/proxy"
	"git.overspace/proxy/selective"
	"git.overspace/proxy/simple"
)

type capturedLogger struct{ *log.Logger }

type upstreamConfig struct{ url *url.URL }

func (c upstreamConfig) SimpleConfig() proxy.SimpleConfig {
	return proxy.SimpleConfig{ProxyURL: c.url}
}

func (c upstreamConfig) SelectiveConfig() proxy.SelectiveConfig {
	return proxy.SelectiveConfig{Rules: map[string]string{"*": "PROXY=" + c.url.String()}}
}

func TestServerAndForwardingUseConfiguredLogger(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	defer upstream.Close()
	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name    string
		factory proxy.Factory
	}{
		{name: "simple", factory: simple.Proxy},
		{name: "selective", factory: selective.Proxy},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var messages bytes.Buffer
			logger := capturedLogger{log.New(&messages, "", 0)}
			srv, err := proxy.New(tt.factory, upstreamConfig{upstreamURL}, logger)
			if err != nil {
				t.Fatal(err)
			}
			defer srv.Close()
			if srv.ErrorLog == nil {
				t.Fatal("server error logger is not configured")
			}
			srv.ErrorLog.Print("server diagnostic")
			if got := messages.String(); got != "server diagnostic\n" {
				t.Fatalf("server log = %q", got)
			}

			messages.Reset()
			response := httptest.NewRecorder()
			srv.Handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://example.test/", nil))
			if response.Code != http.StatusBadGateway {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusBadGateway)
			}
			if got := messages.String(); !strings.Contains(got, "http: proxy error:") {
				t.Errorf("forwarding error missing from configured log: %q", got)
			}
		})
	}
}
