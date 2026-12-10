package proxy_test

import (
	"bytes"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"git.overspace/proxy"
	"git.overspace/proxy/selective"
	"git.overspace/proxy/simple"
	projectlog "git.overspace/utils/log"
)

type logBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

func TestProxyUsesConfiguredLogChannels(t *testing.T) {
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
		factory func(projectlog.Logger) (proxy.Proxy, error)
	}{
		{name: "simple", factory: func(logger projectlog.Logger) (proxy.Proxy, error) {
			return simple.Proxy(simple.Config{ProxyURL: upstreamURL}, logger)
		}},
		{name: "selective", factory: func(logger projectlog.Logger) (proxy.Proxy, error) {
			return selective.New(selective.Config{
				Rules: map[string]string{"*": "PROXY=" + upstream.URL},
			}, logger)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var diagnostics, messages logBuffer
			logger := projectlog.New(log.New(&diagnostics, "", 0), log.New(&messages, "", 0))
			srv, err := tt.factory(logger)
			if err != nil {
				t.Fatal(err)
			}
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				srv.Close()
				t.Fatal(err)
			}
			serveDone := srv.AsyncServe(listener)
			t.Cleanup(func() {
				if err := srv.Close(); err != nil {
					t.Error(err)
				}
				select {
				case err, open := <-serveDone:
					if open {
						t.Errorf("AsyncServe returned %v, want a closed channel", err)
					}
				case <-time.After(5 * time.Second):
					t.Error("proxy server did not stop")
				}
			})

			proxyURL := &url.URL{Scheme: "http", Host: listener.Addr().String()}
			transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
			response, err := client.Get("http://example.test/")
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusBadGateway {
				t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusBadGateway)
			}
			listenMessage := "Establishing listening on " + listener.Addr().String()
			if got := messages.String(); !strings.Contains(got, listenMessage) || strings.Contains(got, "http: proxy error:") {
				t.Errorf("ordinary log = %q, want listening notice without the forwarding error", got)
			}
			if got := diagnostics.String(); !strings.Contains(got, "http: proxy error:") || strings.Contains(got, listenMessage) {
				t.Errorf("error log = %q, want forwarding error without the listening notice", got)
			}
		})
	}
}
