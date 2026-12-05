package internal

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type addressWriter struct {
	addresses chan string
}

func startTestRun(t *testing.T, cfg *Config) (string, context.CancelFunc, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	addresses := make(chan string, 1)
	finished := make(chan error, 1)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		finished <- Run(ctx, cfg, log.New(addressWriter{addresses}, "", 0))
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-stopped:
		case <-time.After(5 * time.Second):
			t.Error("Run did not stop")
		}
	})
	select {
	case address := <-addresses:
		return address, cancel, finished
	case <-time.After(5 * time.Second):
		t.Fatal("server did not start")
		return "", cancel, finished
	}
}

func TestRunTunnelShutdown(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(fmt.Sprintf("timeout=%t", timeout), func(t *testing.T) {
			upstreamClosed := make(chan struct{})
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(upstreamClosed)
				conn, rw, err := w.(http.Hijacker).Hijack()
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
				io.Copy(conn, rw.Reader)
			}))
			defer upstream.Close()
			upstreamURL, err := url.Parse(upstream.URL)
			if err != nil {
				t.Fatal(err)
			}
			address, cancel, finished := startTestRun(t, &Config{ListenAddress: "127.0.0.1:0", ProxyURL: upstreamURL})
			client, err := net.DialTimeout("tcp", address, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			client.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err := io.WriteString(client, "CONNECT example.test:443 HTTP/1.1\r\nHost: example.test:443\r\n\r\n"); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(client)
			response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
			if err != nil || response.StatusCode != http.StatusOK {
				t.Fatalf("CONNECT = %v, %v", response, err)
			}
			// Обмен подтверждает переход обработчика к установленному туннелю.
			if _, err := io.WriteString(client, "ready"); err != nil {
				t.Fatal(err)
			}
			payload := make([]byte, len("ready"))
			if _, err := io.ReadFull(reader, payload); err != nil || string(payload) != "ready" {
				t.Fatalf("tunnel echo = %q, %v", payload, err)
			}
			cancel()
			if !timeout {
				select {
				case err := <-finished:
					t.Fatalf("Run returned before the tunnel finished: %v", err)
				case <-time.After(50 * time.Millisecond):
				}
				if err := client.(*net.TCPConn).CloseWrite(); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case err := <-finished:
				if err != nil {
					t.Fatalf("Run() = %v", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("Run exceeded the shutdown timeout")
			}
			if data, err := io.ReadAll(reader); err != nil || len(data) != 0 {
				t.Fatalf("tunnel after shutdown = %q, %v; want EOF", data, err)
			}
			select {
			case <-upstreamClosed:
			case <-time.After(time.Second):
				t.Fatal("upstream tunnel remains open after Run returned")
			}
		})
	}
}

func TestRunHTTPShutdownTimeout(t *testing.T) {
	started, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
			close(canceled)
		case <-release:
		}
	}))
	defer upstream.Close()
	defer close(release)
	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	address, cancel, finished := startTestRun(t, &Config{ListenAddress: "127.0.0.1:0", ProxyURL: upstreamURL})
	transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: address}), DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	requestDone := make(chan error, 1)
	go func() {
		response, err := client.Get("http://example.test/blocked")
		if response != nil {
			response.Body.Close()
		}
		requestDone <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream request did not start")
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Run() = %v, want shutdown deadline", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run exceeded the shutdown timeout")
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("active upstream request was not canceled")
	}
	select {
	case err := <-requestDone:
		if err == nil {
			t.Fatal("active client request completed without a connection error")
		}
	case <-time.After(time.Second):
		t.Fatal("active client connection remains open")
	}
}

func (w addressWriter) Write(p []byte) (int, error) {
	const prefix = "Establishing listening on "
	if message := string(p); strings.HasPrefix(message, prefix) {
		w.addresses <- strings.TrimSpace(strings.TrimPrefix(message, prefix))
	}
	return len(p), nil
}

func TestRun(t *testing.T) {
	t.Run("invalid proxy configuration", func(t *testing.T) {
		err := Run(context.Background(), &Config{ProxyURL: &url.URL{Scheme: "https", Host: "proxy.test:3128"}}, log.New(io.Discard, "", 0))
		if err == nil || !strings.HasPrefix(err.Error(), "proxy: ") {
			t.Fatalf("Run() = %v, want proxy configuration error", err)
		}
	})

	t.Run("invalid configuration", func(t *testing.T) {
		err := Run(context.Background(), &Config{ListenAddress: "127.0.0.1"}, log.New(io.Discard, "", 0))
		if err == nil || !strings.HasPrefix(err.Error(), "config: ") {
			t.Fatalf("Run() = %v, want configuration error", err)
		}
	})

	t.Run("HTTP requests and cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		addresses := make(chan string, 1)
		finished := make(chan error, 1)
		go func() {
			finished <- Run(ctx, &Config{ListenAddress: "127.0.0.1:0"}, log.New(addressWriter{addresses}, "", 0))
		}()
		t.Cleanup(func() {
			cancel()
			select {
			case err := <-finished:
				if err != nil {
					t.Errorf("Run() = %v, want nil after cancellation", err)
				}
			case <-time.After(5 * time.Second):
				t.Error("Run() did not stop after cancellation")
			}
		})
		var address string
		select {
		case address = <-addresses:
		case <-time.After(5 * time.Second):
			t.Fatal("server did not start")
		}
		transport := &http.Transport{DisableKeepAlives: true}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodConnect} {
			req, err := http.NewRequest(method, "http://"+address+"/example", nil)
			if err != nil {
				t.Fatal(err)
			}
			response, err := client.Do(req)
			if err != nil {
				t.Fatalf("%s request: %v", method, err)
			}
			body, err := io.ReadAll(response.Body)
			response.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != http.StatusForbidden || string(body) != "Forbidden\n" {
				t.Errorf("%s response = %d %q, want 403 Forbidden", method, response.StatusCode, body)
			}
		}
	})
}

func TestRunListenFailure(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	err = Run(t.Context(), &Config{ListenAddress: listener.Addr().String()}, log.New(io.Discard, "", 0))
	if err == nil || !strings.HasPrefix(err.Error(), "listen: ") {
		t.Fatalf("Run() = %v; want listener error", err)
	}
}

func TestRunSelectiveRules(t *testing.T) {
	address, cancel, finished := startTestRun(t, &Config{
		ListenAddress: "127.0.0.1:0",
		Rules:         map[string]string{"com": "HTTP/451", "xx.com": "HTTP/429", "500.xx.com": "HTTP/404"},
		DefaultRule:   "HTTP/503",
	})
	transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: address})}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	for host, want := range map[string]int{
		"example.com": 451, "aa.xx.com": 429, "www.aa.500.xx.com": 404, "example.net": 503,
	} {
		response, err := client.Get("http://" + host + "/resource")
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != want || !response.Close {
			t.Errorf("response for %s = %d, close=%t; want %d and closed connection", host, response.StatusCode, response.Close, want)
		}
	}
	cancel()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop")
	}
}
