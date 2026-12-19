package tunnel

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestDialDirect(t *testing.T) {
	address := tcpPeer(t, func(conn net.Conn) error {
		payload := make([]byte, len("direct data"))
		if _, err := io.ReadFull(conn, payload); err != nil {
			return err
		}
		_, err := conn.Write(payload)
		return err
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h := &component{}
	conn, reader, err := h.dial(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	cancel()
	if _, err := io.WriteString(conn, "direct data"); err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, len("direct data"))
	if _, err := io.ReadFull(reader, payload); err != nil || string(payload) != "direct data" {
		t.Fatalf("direct tunnel data = %q, %v", payload, err)
	}
}

func TestDialSOCKS5PreservesHalfClose(t *testing.T) {
	const target = "example.test:443"
	address := tcpPeer(t, func(conn net.Conn) error {
		if _, err := readSetupRequest(conn, "socks5"); err != nil {
			return err
		}
		if _, err := io.WriteString(conn, "\x05\x00"); err != nil {
			return err
		}
		const want = "\x05\x01\x00\x03\x0cexample.test\x01\xbb"
		request := make([]byte, len(want))
		if _, err := io.ReadFull(conn, request); err != nil {
			return err
		}
		if string(request) != want {
			return fmt.Errorf("unexpected SOCKS5 connection request: %x", request)
		}
		if _, err := io.WriteString(conn, "\x05\x00\x00\x01\x7f\x00\x00\x01\x00\x00"); err != nil {
			return err
		}
		payload, err := io.ReadAll(conn)
		if err != nil || string(payload) != "ping" {
			return fmt.Errorf("data before EOF = %q, error = %v; want ping", payload, err)
		}
		_, err = io.WriteString(conn, "pong")
		return err
	})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	h := &component{proxyURL: &url.URL{Scheme: "socks5h", Host: address}}
	conn, reader, err := h.dial(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	half, ok := conn.(interface{ CloseWrite() error })
	if !ok {
		t.Fatal("SOCKS5 connection does not support half-close")
	}
	if err := half.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(reader); err != nil || string(got) != "pong" {
		t.Errorf("data after CloseWrite = %q, error = %v; want pong", got, err)
	}
}

func TestDialUnsupportedProxy(t *testing.T) {
	for _, scheme := range []string{"socks4", "ftp", ""} {
		t.Run(scheme, func(t *testing.T) {
			h := &component{proxyURL: &url.URL{Scheme: scheme, Host: "proxy.test:8080"}}
			conn, reader, err := h.dial(t.Context(), "example.test:443")
			if err == nil || conn != nil || reader != nil || !strings.Contains(err.Error(), "unsupported proxy scheme") {
				t.Fatalf("unsupported proxy result = %v, %v, %v", conn, reader, err)
			}
		})
	}
}

func TestDialCanceled(t *testing.T) {
	for _, proxyURL := range []*url.URL{
		nil,
		{Scheme: "http", Host: "127.0.0.1:1"},
		{Scheme: "https", Host: "127.0.0.1:1"},
		{Scheme: "socks5", Host: "127.0.0.1:1"},
	} {
		t.Run(fmt.Sprint(proxyURL), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			h := &component{proxyURL: proxyURL}
			conn, reader, err := h.dial(ctx, "127.0.0.1:1")
			if !errors.Is(err, context.Canceled) || conn != nil || reader != nil {
				t.Fatalf("canceled dial = %v, %v, %v", conn, reader, err)
			}
		})
	}
}

func TestDialHTTP(t *testing.T) {
	for _, user := range []*url.Userinfo{nil, url.User("username"), url.UserPassword("user@name", "p@ss:word")} {
		t.Run(fmt.Sprint(user), func(t *testing.T) {
			address := tcpPeer(t, func(conn net.Conn) error {
				reader := bufio.NewReader(conn)
				request, err := http.ReadRequest(reader)
				if err != nil {
					return err
				}
				if request.Method != http.MethodConnect || request.Host != "example.test:443" || request.URL.Host != "example.test:443" {
					return fmt.Errorf("CONNECT request = %s %s, host %q", request.Method, request.URL, request.Host)
				}
				wantAuth := ""
				if user != nil {
					password, _ := user.Password()
					auth := &http.Request{Header: make(http.Header)}
					auth.SetBasicAuth(user.Username(), password)
					wantAuth = auth.Header.Get("Authorization")
				}
				if request.Header.Get("Proxy-Authorization") != wantAuth {
					return fmt.Errorf("proxy authorization = %q, want %q", request.Header.Get("Proxy-Authorization"), wantAuth)
				}
				if _, err := io.WriteString(conn, "HTTP/1.1 102 Processing\r\n\r\n"+
					"HTTP/1.1 103 Early Hints\r\n\r\n"+
					"HTTP/1.1 200 Connection Established\r\n\r\nbuffered banner"); err != nil {
					return err
				}
				payload := make([]byte, len("client data"))
				if _, err := io.ReadFull(reader, payload); err != nil {
					return err
				}
				_, err = conn.Write(payload)
				return err
			})
			h := &component{proxyURL: &url.URL{Scheme: "HTTP", Host: address, User: user}}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			conn, reader, err := h.dial(ctx, "example.test:443")
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(3 * time.Second))
			cancel()
			banner := make([]byte, len("buffered banner"))
			if _, err := io.ReadFull(reader, banner); err != nil || string(banner) != "buffered banner" {
				t.Fatalf("buffered upstream data = %q, %v", banner, err)
			}
			if _, err := io.WriteString(conn, "client data"); err != nil {
				t.Fatalf("write after setup context canceled: %v", err)
			}
			payload := make([]byte, len("client data"))
			if _, err := io.ReadFull(reader, payload); err != nil || string(payload) != "client data" {
				t.Fatalf("upstream tunnel data = %q, %v", payload, err)
			}
		})
	}
}

func TestDialHTTPResponses(t *testing.T) {
	for _, tt := range []struct {
		name, response string
		status         proxyStatusError
		wantOK         bool
	}{
		{name: "other successful status", response: "HTTP/1.1 204 No Content\r\n\r\n", wantOK: true},
		{name: "forbidden", response: "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n", status: 403},
		{name: "final failure after informational response", response: "HTTP/1.1 103 Early Hints\r\n\r\nHTTP/1.1 503 Service Unavailable\r\n\r\n", status: 503},
		{name: "unexpected protocol switch", response: "HTTP/1.1 101 Switching Protocols\r\n\r\n", status: 101},
		{name: "authentication required", response: "HTTP/1.1 407 Proxy Authentication Required\r\n\r\n", status: 407},
		{name: "upstream unavailable", response: "HTTP/1.1 503 Service Unavailable\r\n\r\n", status: 503},
		{name: "redirect", response: "HTTP/1.1 302 Found\r\n\r\n", status: 302},
		{name: "malformed response", response: "invalid response\r\n\r\n"},
		{name: "upstream closed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			address := tcpPeer(t, func(conn net.Conn) error {
				if _, err := http.ReadRequest(bufio.NewReader(conn)); err != nil {
					return err
				}
				_, err := io.WriteString(conn, tt.response)
				return err
			})
			h := &component{proxyURL: &url.URL{Scheme: "http", Host: address}}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			conn, reader, err := h.dial(ctx, "example.test:443")
			if tt.wantOK {
				if err != nil || conn == nil || reader == nil {
					t.Fatalf("successful CONNECT = %v, %v, %v", conn, reader, err)
				}
				conn.Close()
				return
			}
			if err == nil || conn != nil || reader != nil {
				t.Fatalf("failed CONNECT = %v, %v, %v", conn, reader, err)
			}
			if tt.status != 0 {
				var status proxyStatusError
				if !errors.As(err, &status) || status != tt.status {
					t.Errorf("CONNECT error = %v, want status %d", err, tt.status)
				}
				if err.Error() != fmt.Sprintf("proxy CONNECT returned HTTP %d", tt.status) {
					t.Errorf("CONNECT error message = %q", err.Error())
				}
			}
		})
	}
}

func TestDialHTTPTimeout(t *testing.T) {
	address := tcpPeer(t, func(conn net.Conn) error {
		if _, err := http.ReadRequest(bufio.NewReader(conn)); err != nil {
			return err
		}
		if _, err := io.WriteString(conn, "HTTP/1.1 103 Early Hints\r\n\r\n"); err != nil {
			return err
		}
		var data [1]byte
		_, err := conn.Read(data[:])
		if err != io.EOF {
			return fmt.Errorf("upstream connection after cancellation: %v", err)
		}
		return nil
	})
	h := &component{proxyURL: &url.URL{Scheme: "http", Host: address}}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	conn, reader, err := h.dial(ctx, "example.test:443")
	if !errors.Is(err, context.DeadlineExceeded) || conn != nil || reader != nil {
		t.Fatalf("CONNECT timeout = %v, %v, %v", conn, reader, err)
	}
}
