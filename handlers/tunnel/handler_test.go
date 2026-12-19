package tunnel

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestHTTPSConnect(t *testing.T) {
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/test" {
			t.Errorf("request path = %q, want /test", r.URL.Path)
		}
		io.WriteString(w, "tunnel response")
	}))
	defer target.Close()

	for _, upstream := range []bool{false, true} {
		t.Run(fmt.Sprintf("upstream=%t", upstream), func(t *testing.T) {
			var proxyURL *url.URL
			var err error
			if upstream {
				upstreamHandler := New(time.Second, 5*time.Second, nil, nil)
				upstreamServer := httptest.NewServer(upstreamHandler)
				defer upstreamServer.Close()
				proxyURL, err = url.Parse(upstreamServer.URL)
				if err != nil {
					t.Fatal(err)
				}
			}
			handler := New(time.Second, 5*time.Second, proxyURL, nil)
			proxyServer := httptest.NewServer(handler)
			defer proxyServer.Close()
			proxyURL, err = url.Parse(proxyServer.URL)
			if err != nil {
				t.Fatal(err)
			}
			transport := target.Client().Transport.(*http.Transport).Clone()
			transport.Proxy = http.ProxyURL(proxyURL)
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
			response, err := client.Get(target.URL + "/test")
			if err != nil {
				t.Fatalf("HTTPS through CONNECT: %v", err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != http.StatusOK || string(body) != "tunnel response" {
				t.Fatalf("response = %d %q, want 200 tunnel response", response.StatusCode, body)
			}
		})
	}
}

func TestConnectBufferedData(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	targetDone := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			targetDone <- err
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		_, err = io.Copy(conn, conn)
		targetDone <- err
	}()

	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	client.SetDeadline(time.Now().Add(5 * time.Second))
	const payload = "buffered tunnel data"
	w := &hijackedResponseWriter{
		ResponseRecorder: httptest.NewRecorder(),
		conn:             server,
		rw: bufio.NewReadWriter(
			bufio.NewReader(strings.NewReader(payload)),
			bufio.NewWriter(server),
		),
	}
	handler := New(time.Second, 5*time.Second, nil, nil)
	request := httptest.NewRequest(http.MethodConnect, listener.Addr().String(), nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.ServeHTTP(w, request)
	}()
	reader := bufio.NewReader(client)
	response, err := http.ReadResponse(reader, request)
	if err != nil {
		t.Fatalf("read CONNECT response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT status = %d, want 200", response.StatusCode)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(reader, got); err != nil {
		t.Fatalf("read buffered tunnel data: %v", err)
	}
	if string(got) != payload {
		t.Fatalf("tunnel data = %q, want %q", got, payload)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("tunnel did not finish")
	}
	if err := <-targetDone; err != nil {
		t.Fatalf("echo tunnel data: %v", err)
	}
}

func TestConnectDialError(t *testing.T) {
	handler := New(time.Second, 5*time.Second, nil, nil)
	proxyServer := httptest.NewServer(handler)
	defer proxyServer.Close()
	proxyURL, err := url.Parse(proxyServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", proxyURL.Host, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(conn, "CONNECT 127.0.0.1:65536 HTTP/1.1\r\nHost: 127.0.0.1:65536\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatalf("read CONNECT error response: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusBadGateway || string(body) != "Bad Gateway\n" {
		t.Fatalf("response = %d %q, want 502 Bad Gateway", response.StatusCode, body)
	}
}
