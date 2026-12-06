package tunnel

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func echoPeer(t *testing.T) string {
	t.Helper()
	return tcpPeer(t, func(conn net.Conn) error {
		_, err := io.Copy(conn, conn)
		return err
	})
}

func openLifecycleTunnel(t *testing.T, h http.Handler, target string) (*net.TCPConn, <-chan struct{}) {
	t.Helper()
	server, client := tcpPair(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		serveTestTunnel(h, server, target)
	}()
	response, err := http.ReadResponse(bufio.NewReader(client), &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT status = %d, want 200", response.StatusCode)
	}
	// Обмен данными подтверждает, что обработчик уже перешёл к relay.
	echoLifecycleData(t, client, "ready")
	return client, done
}

func echoLifecycleData(t *testing.T, client net.Conn, payload string) {
	t.Helper()
	if _, err := io.WriteString(client, payload); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(client, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != payload {
		t.Fatalf("echo = %q, want %q", got, payload)
	}
}

func waitStopping(t *testing.T, h http.Handler) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		w := &failingHijacker{ResponseRecorder: httptest.NewRecorder()}
		h.ServeHTTP(w, httptest.NewRequest(http.MethodConnect, "example.test:443", nil))
		if w.Code == http.StatusServiceUnavailable {
			if w.calls != 0 {
				t.Fatal("stopped handler attempted hijacking")
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("handler did not stop accepting tunnels")
}

func TestShutdownWaitsForTunnel(t *testing.T) {
	h := New(time.Second, 0, nil)
	t.Cleanup(func() { h.Close() })
	client, done := openLifecycleTunnel(t, h, echoPeer(t))
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	shutdownDone := make(chan error, 1)
	go func() { shutdownDone <- h.Shutdown(ctx) }()
	waitStopping(t, h)
	select {
	case err := <-shutdownDone:
		t.Fatalf("Shutdown returned with an active tunnel: %v", err)
	default:
	}
	echoLifecycleData(t, client, "traffic during shutdown")
	if err := client.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(client); err != nil || len(data) != 0 {
		t.Fatalf("tunnel completion = %q, %v", data, err)
	}
	waitTunnel(t, done)
	if err := <-shutdownDone; err != nil {
		t.Fatal(err)
	}
}

func TestShutdownContextLeavesTunnelOpen(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(fmt.Sprintf("timeout=%t", timeout), func(t *testing.T) {
			h := New(time.Second, 0, nil)
			t.Cleanup(func() { h.Close() })
			client, done := openLifecycleTunnel(t, h, echoPeer(t))
			ctx, cancel := context.WithCancel(t.Context())
			want := context.Canceled
			if timeout {
				cancel()
				ctx, cancel = context.WithTimeout(t.Context(), time.Millisecond)
				want = context.DeadlineExceeded
			} else {
				cancel()
			}
			defer cancel()
			if err := h.Shutdown(ctx); !errors.Is(err, want) {
				t.Fatalf("Shutdown error = %v, want %v", err, want)
			}
			waitStopping(t, h)
			echoLifecycleData(t, client, "traffic after context cancellation")
			if err := h.Close(); err != nil {
				t.Fatal(err)
			}
			waitTunnel(t, done)
		})
	}
}

func TestCloseInterruptsTunnels(t *testing.T) {
	for _, shutdownFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("shutdownFirst=%t", shutdownFirst), func(t *testing.T) {
			h := New(time.Second, 0, nil)
			t.Cleanup(func() { h.Close() })
			var clients []net.Conn
			var handlers []<-chan struct{}
			for range 3 {
				client, done := openLifecycleTunnel(t, h, echoPeer(t))
				clients = append(clients, client)
				handlers = append(handlers, done)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			var shutdownDone chan error
			if shutdownFirst {
				shutdownDone = make(chan error, 1)
				go func() { shutdownDone <- h.Shutdown(ctx) }()
				waitStopping(t, h)
			}
			if err := h.Close(); err != nil {
				t.Fatal(err)
			}
			waitStopping(t, h)
			for _, done := range handlers {
				waitTunnel(t, done)
			}
			for _, client := range clients {
				var b [1]byte
				if _, err := client.Read(b[:]); err != io.EOF {
					t.Fatalf("client read after Close = %v, want EOF", err)
				}
			}
			if shutdownFirst {
				if err := <-shutdownDone; err != nil {
					t.Fatal(err)
				}
			}
			if err := h.Close(); err != nil {
				t.Fatalf("repeated Close: %v", err)
			}
			if err := h.Shutdown(ctx); err != nil {
				t.Fatalf("Shutdown after Close: %v", err)
			}
		})
	}
}

func TestShutdownCancelsUpstreamHandshake(t *testing.T) {
	for _, scheme := range []string{"http", "https", "socks5"} {
		for _, force := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/force=%t", scheme, force), func(t *testing.T) {
				connected := make(chan struct{})
				address := tcpPeer(t, func(conn net.Conn) error {
					reader, err := readSetupRequest(conn, scheme)
					if err != nil {
						return err
					}
					close(connected)
					if _, err := io.Copy(io.Discard, reader); err != nil {
						return fmt.Errorf("upstream did not close after stop: %w", err)
					}
					return nil
				})
				h := New(0, 0, &url.URL{Scheme: scheme, Host: address})
				t.Cleanup(func() { h.Close() })
				server, client := tcpPair(t)
				done := make(chan struct{})
				go func() {
					defer close(done)
					serveTestTunnel(h, server, "example.test:443")
				}()
				waitTunnel(t, connected)
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				var err error
				if force {
					err = h.Close()
				} else {
					err = h.Shutdown(ctx)
				}
				if err != nil {
					t.Fatal(err)
				}
				waitTunnel(t, done)
				var b [1]byte
				if _, err := client.Read(b[:]); err != io.EOF {
					t.Fatalf("client read after stop = %v, want EOF", err)
				}
			})
		}
	}
}

func TestShutdownCancelsDirectSetup(t *testing.T) {
	connected := make(chan struct{})
	address := tcpPeer(t, func(conn net.Conn) error {
		close(connected)
		var b [1]byte
		if _, err := conn.Read(b[:]); err != io.EOF {
			return fmt.Errorf("direct peer read after stop = %v, want EOF", err)
		}
		return nil
	})
	h := New(0, 0, nil)
	t.Cleanup(func() { h.Close() })
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	client.SetDeadline(time.Now().Add(3 * time.Second))
	done := make(chan struct{})
	go func() {
		defer close(done)
		serveTestTunnel(h, server, address)
	}()
	waitTunnel(t, connected)
	// Клиент не читает ответ CONNECT: запись ответа остаётся частью установления.
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := h.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	waitTunnel(t, done)
	var b [1]byte
	if _, err := client.Read(b[:]); err != io.EOF {
		t.Fatalf("client read after setup cancellation = %v, want EOF", err)
	}
}

type pausedHijacker struct {
	*hijackedResponseWriter
	entered chan struct{}
	resume  chan struct{}
}

func (w *pausedHijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	close(w.entered)
	<-w.resume
	return w.hijackedResponseWriter.Hijack()
}

func TestStopDuringHijack(t *testing.T) {
	for _, force := range []bool{false, true} {
		t.Run(fmt.Sprintf("force=%t", force), func(t *testing.T) {
			h := New(0, 0, nil)
			t.Cleanup(func() { h.Close() })
			server, client := tcpPair(t)
			w := &pausedHijacker{
				hijackedResponseWriter: &hijackedResponseWriter{
					ResponseRecorder: httptest.NewRecorder(),
					conn:             server,
					rw:               bufio.NewReadWriter(bufio.NewReader(server), bufio.NewWriter(server)),
				},
				entered: make(chan struct{}),
				resume:  make(chan struct{}),
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				h.ServeHTTP(w, httptest.NewRequest(http.MethodConnect, "127.0.0.1:65536", nil))
			}()
			waitTunnel(t, w.entered)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			shutdownDone := make(chan error, 1)
			go func() { shutdownDone <- h.Shutdown(ctx) }()
			waitStopping(t, h)
			select {
			case err := <-shutdownDone:
				t.Fatalf("Shutdown missed an in-progress Hijack: %v", err)
			default:
			}
			if force {
				if err := h.Close(); err != nil {
					t.Fatal(err)
				}
			}
			close(w.resume)
			waitTunnel(t, done)
			if err := <-shutdownDone; err != nil {
				t.Fatal(err)
			}
			var b [1]byte
			if _, err := client.Read(b[:]); err != io.EOF {
				t.Fatalf("late hijacked connection read = %v, want EOF", err)
			}
		})
	}
}

func TestStopWithoutSessions(t *testing.T) {
	for _, force := range []bool{false, true} {
		t.Run(fmt.Sprintf("force=%t", force), func(t *testing.T) {
			h := New(0, 0, nil)
			var err error
			if force {
				err = h.Close()
			} else {
				err = h.Shutdown(t.Context())
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := h.Shutdown(t.Context()); err != nil {
				t.Fatalf("repeated Shutdown() = %v", err)
			}
			if err := h.Close(); err != nil {
				t.Fatalf("repeated Close() = %v", err)
			}
		})
	}
}

type closeErrorConn struct {
	net.Conn
	err error
}

func (c closeErrorConn) Close() error {
	c.Conn.Close()
	return c.err
}

func TestShutdownJoinsConnectionAndContextErrors(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	defer server.Close()
	want := errors.New("connection close failed")
	setup, cancelSetup := context.WithCancel(t.Context())
	defer cancelSetup()
	h := New(0, 0, nil).(*component)
	s := &session{client: closeErrorConn{server, want}, cancel: cancelSetup}
	h.sessions[s] = struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := h.Shutdown(ctx)
	if !errors.Is(err, want) || !errors.Is(err, context.Canceled) {
		t.Fatalf("Shutdown() = %v; want connection and context errors", err)
	}
	if setup.Err() != context.Canceled {
		t.Fatal("setup context was not canceled")
	}
	h.remove(s)
	if err := h.Close(); err != nil {
		t.Fatalf("Close() after session removal = %v", err)
	}
}
