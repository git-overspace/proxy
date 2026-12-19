package tunnel

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestServeHTTPRequiresHijacker(t *testing.T) {
	h := New(time.Second, time.Second, nil, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodConnect, "example.test:443", nil))
	if w.Code != http.StatusInternalServerError || w.Body.String() != "webserver doesn't support hijacking\n" {
		t.Fatalf("response without hijacker = %d %q", w.Code, w.Body.String())
	}
}

func TestServeHTTPHijackError(t *testing.T) {
	h := New(time.Second, time.Second, nil, nil)
	w := &failingHijacker{ResponseRecorder: httptest.NewRecorder()}
	h.ServeHTTP(w, httptest.NewRequest(http.MethodConnect, "example.test:443", nil))
	if w.Code != http.StatusInternalServerError || w.Body.String() != "hijack failed\n" || w.calls != 1 {
		t.Fatalf("hijack error response = %d %q, hijack calls = %d", w.Code, w.Body.String(), w.calls)
	}
}

func TestServeHTTPRejectsOtherMethods(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodHead} {
		t.Run(method, func(t *testing.T) {
			h := New(time.Second, time.Second, nil, nil)
			w := &failingHijacker{ResponseRecorder: httptest.NewRecorder()}
			h.ServeHTTP(w, httptest.NewRequest(method, "http://example.test/", nil))
			if w.Code != http.StatusForbidden || w.calls != 0 {
				t.Fatalf("rejected request = status %d, hijack calls %d; want 403 and no hijack", w.Code, w.calls)
			}
		})
	}
}

func TestResponseError(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		want int
	}{
		{name: "dial failure", err: errors.New("dial failed"), want: 502},
		{name: "timeout", err: fmt.Errorf("dial: %w", os.ErrDeadlineExceeded), want: 504},
		{name: "upstream forbidden", err: proxyStatusError(403), want: 403},
		{name: "wrapped upstream error", err: fmt.Errorf("upstream: %w", proxyStatusError(503)), want: 503},
		{name: "upstream authentication", err: proxyStatusError(407), want: 502},
		{name: "upstream redirect", err: proxyStatusError(302), want: 302},
		{name: "upstream informational", err: proxyStatusError(100), want: 502},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server, client := net.Pipe()
			defer server.Close()
			defer client.Close()
			client.SetDeadline(time.Now().Add(3 * time.Second))
			h := &component{dialTimeout: time.Second}
			done := make(chan struct{})
			go func() {
				defer close(done)
				defer server.Close()
				h.responseError(server, tt.err)
			}()
			response, err := http.ReadResponse(bufio.NewReader(client), &http.Request{Method: http.MethodConnect})
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			wantBody := http.StatusText(tt.want) + "\n"
			if response.StatusCode != tt.want || string(body) != wantBody {
				t.Errorf("error response = %d %q, want %d %q", response.StatusCode, body, tt.want, wantBody)
			}
			if !response.Close || response.ContentLength != int64(len(body)) {
				t.Errorf("error response framing: close=%t, length=%d", response.Close, response.ContentLength)
			}
			if response.Header.Get("Content-Type") != "text/plain; charset=utf-8" || response.Header.Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("error response headers = %v", response.Header)
			}
			waitTunnel(t, done)
		})
	}
}

func TestServeTunnelSetupWriteFailure(t *testing.T) {
	address := tcpPeer(t, func(conn net.Conn) error {
		var data [1]byte
		_, err := conn.Read(data[:])
		if err != io.EOF {
			return fmt.Errorf("upstream should be closed after response write failure: %v", err)
		}
		return nil
	})
	server, client := net.Pipe()
	defer server.Close()
	client.Close()
	h := New(time.Second, 0, nil, nil)
	serveTestTunnel(h, server, address)
}

func TestServeTunnelWithoutDialTimeout(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second} {
		t.Run(timeout.String(), func(t *testing.T) {
			address := tcpPeer(t, func(conn net.Conn) error {
				payload := make([]byte, len("data"))
				if _, err := io.ReadFull(conn, payload); err != nil {
					return err
				}
				_, err := conn.Write(payload)
				return err
			})
			server, client := net.Pipe()
			defer server.Close()
			defer client.Close()
			client.SetDeadline(time.Now().Add(3 * time.Second))
			h := New(timeout, 0, nil, nil)
			done := make(chan struct{})
			go func() {
				defer close(done)
				serveTestTunnel(h, server, address)
			}()
			reader := bufio.NewReader(client)
			response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
			if err != nil || response.StatusCode != http.StatusOK {
				t.Fatalf("CONNECT without timeout: response=%v, error=%v", response, err)
			}
			if _, err := io.WriteString(client, "data"); err != nil {
				t.Fatal(err)
			}
			payload := make([]byte, len("data"))
			if _, err := io.ReadFull(reader, payload); err != nil || string(payload) != "data" {
				t.Fatalf("tunnel data = %q, %v", payload, err)
			}
			client.Close()
			waitTunnel(t, done)
		})
	}
}

func TestServeTunnelTimeoutResponse(t *testing.T) {
	for _, scheme := range []string{"http", "https", "socks5"} {
		t.Run(scheme, func(t *testing.T) {
			t.Parallel()
			address := tcpPeer(t, func(conn net.Conn) error {
				reader, err := readSetupRequest(conn, scheme)
				if err != nil {
					return err
				}
				if _, err := io.Copy(io.Discard, reader); err != nil {
					return fmt.Errorf("upstream not closed after setup timeout: %w", err)
				}
				return nil
			})
			server, client := net.Pipe()
			defer server.Close()
			defer client.Close()
			client.SetDeadline(time.Now().Add(3 * time.Second))
			var logs bytes.Buffer
			h := New(200*time.Millisecond, 0, &url.URL{Scheme: scheme, Host: address}, log.New(&logs, "", 0))
			done := make(chan struct{})
			go func() {
				defer close(done)
				serveTestTunnel(h, server, "example.test:443")
			}()
			response, err := http.ReadResponse(bufio.NewReader(client), &http.Request{Method: http.MethodConnect})
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			if err != nil || response.StatusCode != http.StatusGatewayTimeout || string(body) != "Gateway Timeout\n" {
				t.Fatalf("setup timeout response = %d %q, %v", response.StatusCode, body, err)
			}
			waitTunnel(t, done)
			if got := logs.String(); got != "CONNECT \"example.test:443\" failed: connection timed out\n" {
				t.Errorf("timeout log = %q, want one entry with the target and timeout reason", got)
			}
		})
	}
}

func TestConnectErrorDoesNotExposeUpstreamCredentials(t *testing.T) {
	for _, test := range []struct {
		name     string
		response string
		reason   string
	}{
		{
			name:     "proxy authentication required",
			response: "HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: 0\r\n\r\n",
			reason:   "proxy CONNECT returned HTTP 407",
		},
		{
			name:     "malformed response with credentials",
			response: "http://private-user:private-password@proxy.test:8080\r\n\r\n",
			reason:   "connection or handshake error",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			address := tcpPeer(t, func(conn net.Conn) error {
				if _, err := readSetupRequest(conn, "http"); err != nil {
					return err
				}
				_, err := io.WriteString(conn, test.response)
				return err
			})
			proxyURL := &url.URL{Scheme: "http", Host: address, User: url.UserPassword("private-user", "private-password")}
			var logs bytes.Buffer
			h := New(time.Second, 0, proxyURL, log.New(&logs, "", 0))
			server, client := tcpPair(t)
			done := make(chan struct{})
			go func() {
				defer close(done)
				serveTestTunnel(h, server, "example.test:443")
			}()
			body, err := io.ReadAll(client)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(body), "private-") || !strings.Contains(string(body), "502 Bad Gateway") {
				t.Errorf("unexpected error details sent to client: %q", body)
			}
			waitTunnel(t, done)
			want := fmt.Sprintf("CONNECT %q failed: %s\n", "example.test:443", test.reason)
			if got := logs.String(); got != want {
				t.Errorf("CONNECT log = %q, want %q", got, want)
			}
		})
	}
}
