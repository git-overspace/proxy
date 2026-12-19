package tunnel

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"git.overspace/proxy"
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

func waitStopping(t *testing.T, h proxy.Handler) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	select {
	case <-h.Done():
	case <-ctx.Done():
		t.Fatal("handler did not stop accepting tunnels")
	}
	w := &failingHijacker{ResponseRecorder: httptest.NewRecorder()}
	h.ServeHTTP(w, httptest.NewRequest(http.MethodConnect, "example.test:443", nil))
	if w.Code != http.StatusServiceUnavailable || w.calls != 0 {
		t.Fatalf("after stopping: status = %d, Hijack calls = %d; want 503 and no Hijack", w.Code, w.calls)
	}
}

func shutdownWithCanceledContext(h proxy.Handler) error {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return h.Shutdown(ctx)
}

func TestShutdownWaitsForTunnel(t *testing.T) {
	h := New(time.Second, 0, nil, nil)
	handlerDone := h.Done()
	t.Cleanup(func() { shutdownWithCanceledContext(h) })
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
	select {
	case <-handlerDone:
	default:
		t.Error("Done() is still open after the handler stopped accepting tunnels")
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

func TestForceStopClosesTunnel(t *testing.T) {
	for _, tt := range []struct {
		name string
		stop func(context.Context, proxy.Handler) error
		want error
	}{
		{name: "abort", stop: func(_ context.Context, h proxy.Handler) error { return h.Abort() }},
		{name: "canceled context", stop: func(ctx context.Context, h proxy.Handler) error {
			ctx, cancel := context.WithCancel(ctx)
			cancel()
			return h.Shutdown(ctx)
		}, want: context.Canceled},
		{name: "deadline", stop: func(ctx context.Context, h proxy.Handler) error {
			ctx, cancel := context.WithTimeout(ctx, time.Millisecond)
			defer cancel()
			return h.Shutdown(ctx)
		}, want: context.DeadlineExceeded},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := New(time.Second, 0, nil, nil)
			t.Cleanup(func() { h.Abort() })
			client, done := openLifecycleTunnel(t, h, echoPeer(t))
			if err := tt.stop(t.Context(), h); !errors.Is(err, tt.want) {
				t.Fatalf("stop = %v, want %v", err, tt.want)
			}
			waitStopping(t, h)
			waitTunnel(t, done)
			var b [1]byte
			if _, err := client.Read(b[:]); err != io.EOF {
				t.Fatalf("client read after stop = %v, want EOF", err)
			}
		})
	}
}

func TestAbortedShutdownInterruptsMultipleTunnels(t *testing.T) {
	for _, shutdownFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("shutdownFirst=%t", shutdownFirst), func(t *testing.T) {
			h := New(time.Second, 0, nil, nil)
			t.Cleanup(func() { shutdownWithCanceledContext(h) })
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
			shutdownWithCanceledContext(h)
			waitStopping(t, h)
			for _, done := range handlers {
				waitTunnel(t, done)
			}
			for _, client := range clients {
				var b [1]byte
				if _, err := client.Read(b[:]); err != io.EOF {
					t.Fatalf("client read after aborted Shutdown = %v, want EOF", err)
				}
			}
			if shutdownFirst {
				if err := <-shutdownDone; err != nil {
					t.Fatal(err)
				}
			}
			if err := shutdownWithCanceledContext(h); err != nil {
				t.Fatalf("Shutdown with canceled context after completion = %v, want nil", err)
			}
			if err := h.Shutdown(ctx); err != nil {
				t.Fatalf("Shutdown after completion = %v, want nil", err)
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
				var logs bytes.Buffer
				h := New(0, 0, &url.URL{Scheme: scheme, Host: address}, log.New(&logs, "", 0))
				t.Cleanup(func() { shutdownWithCanceledContext(h) })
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
					err = h.Abort()
				} else {
					err = h.Shutdown(ctx)
				}
				if err != nil {
					t.Fatal(err)
				}
				waitTunnel(t, done)
				if got := logs.String(); got != "" {
					t.Errorf("shutdown logged a canceled handshake: %q", got)
				}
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
	h := New(0, 0, nil, nil)
	t.Cleanup(func() { shutdownWithCanceledContext(h) })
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
			h := New(0, 0, nil, nil)
			t.Cleanup(func() { shutdownWithCanceledContext(h) })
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
				if err := h.Abort(); err != nil {
					t.Fatalf("Abort during Hijack: %v", err)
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
			h := New(0, 0, nil, nil)
			var err error
			if force {
				err = shutdownWithCanceledContext(h)
			} else {
				err = h.Shutdown(t.Context())
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := h.Shutdown(t.Context()); err != nil {
				t.Fatalf("repeated Shutdown() = %v", err)
			}
			if err := shutdownWithCanceledContext(h); err != nil {
				t.Fatalf("Shutdown with canceled context after completion = %v, want nil", err)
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

func TestShutdownPreservesConnectionCloseError(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	defer server.Close()
	want := errors.New("connection close failed")
	setup, cancelSetup := context.WithCancel(t.Context())
	defer cancelSetup()
	h := New(0, 0, nil, nil).(*component)
	s := &session{client: closeErrorConn{server, want}, cancel: cancelSetup}
	h.sessions[s] = struct{}{}
	err := shutdownWithCanceledContext(h)
	if !errors.Is(err, want) || !errors.Is(err, context.Canceled) {
		t.Fatalf("Shutdown() = %v; want connection close error %v and context.Canceled", err, want)
	}
	if setup.Err() != context.Canceled {
		t.Fatal("setup context was not canceled")
	}
	h.remove(s)
	if err := shutdownWithCanceledContext(h); err != nil {
		t.Fatalf("Shutdown() after session removal = %v", err)
	}
}
