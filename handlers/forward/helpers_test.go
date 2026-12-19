package forward

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"git.overspace/proxy"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func shutdownWithCanceledContext(h proxy.Handler) error {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return h.Shutdown(ctx)
}

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

const (
	testWebSocketKey    = "dGhlIHNhbXBsZSBub25jZQ=="
	testWebSocketAccept = "s3pPLMBiTxaQ9kYGzzhZRbK+xOo="
)

func openWebSocket(t *testing.T) (context.Context, proxy.Handler, net.Conn, *bufio.Reader, <-chan error) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	t.Cleanup(cancel)
	backendDone := make(chan error, 1)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Proto != "HTTP/1.1" || r.TLS != nil ||
			!strings.EqualFold(r.Header.Get("Connection"), "upgrade") ||
			!strings.EqualFold(r.Header.Get("Upgrade"), "websocket") ||
			r.Header.Get("Sec-WebSocket-Version") != "13" || r.Header.Get("Sec-WebSocket-Key") != testWebSocketKey {
			http.Error(w, "invalid WebSocket handshake", http.StatusBadRequest)
			return
		}
		conn, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			backendDone <- err
			return
		}
		defer conn.Close()
		if err = conn.SetDeadline(deadline); err == nil {
			_, err = buf.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: " + testWebSocketAccept + "\r\n\r\n")
		}
		if err == nil {
			err = buf.Flush()
		}
		if err == nil {
			err = echoWebSocketFrame(conn, buf.Reader)
		}
		backendDone <- err
	}))
	t.Cleanup(backend.Close)
	h := New(time.Second, 0, nil, log.Default())
	frontend := httptest.NewServer(h)
	t.Cleanup(frontend.Close)
	t.Cleanup(func() { h.Abort() })
	client, err := (&net.Dialer{}).DialContext(ctx, "tcp", frontend.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	if err := client.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(client, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: %s\r\n\r\n",
		backend.URL, backend.Listener.Addr(), testWebSocketKey); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(client)
	resp, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("WebSocket upgrade status = %d, want 101", resp.StatusCode)
	}
	if !strings.EqualFold(resp.Header.Get("Connection"), "upgrade") ||
		!strings.EqualFold(resp.Header.Get("Upgrade"), "websocket") || resp.Header.Get("Sec-WebSocket-Accept") != testWebSocketAccept {
		t.Fatalf("invalid WebSocket response headers: %v", resp.Header)
	}
	return ctx, h, client, reader, backendDone
}

func echoWebSocketFrame(conn net.Conn, r *bufio.Reader) error {
	// Один финальный текстовый кадр клиента: заголовок, маска и байт данных.
	var frame [7]byte
	if _, err := io.ReadFull(r, frame[:]); err != nil {
		return err
	}
	if frame[0] != 0x81 || frame[1] != 0x81 {
		return fmt.Errorf("expected a masked one-byte text frame, got % x", frame)
	}
	if _, err := conn.Write([]byte{0x81, 0x01, frame[6] ^ frame[2]}); err != nil {
		return err
	}
	_, err := io.Copy(io.Discard, r)
	return err
}

func checkWebSocketEcho(t *testing.T, client net.Conn, reader *bufio.Reader) {
	t.Helper()
	const mask = 0x12
	if _, err := client.Write([]byte{0x81, 0x81, mask, 0x34, 0x56, 0x78, 'x' ^ mask}); err != nil {
		t.Fatal(err)
	}
	var frame [3]byte
	if _, err := io.ReadFull(reader, frame[:]); err != nil {
		t.Fatal(err)
	}
	if want := [3]byte{0x81, 0x01, 'x'}; frame != want {
		t.Fatalf("echo frame = % x, want % x", frame, want)
	}
}

func checkUpgradeBackendClosed(t *testing.T, ctx context.Context, backendDone <-chan error) {
	t.Helper()
	select {
	case err := <-backendDone:
		if err != nil {
			t.Fatalf("backend connection: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("backend connection stayed open")
	}
}
