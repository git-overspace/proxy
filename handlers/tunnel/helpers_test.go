package tunnel

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type failingHijacker struct {
	*httptest.ResponseRecorder
	calls int
}

func (w *failingHijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.calls++
	return nil, nil, errors.New("hijack failed")
}

type hijackedResponseWriter struct {
	*httptest.ResponseRecorder
	conn net.Conn
	rw   *bufio.ReadWriter
}

func (w *hijackedResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.conn, w.rw, nil
}

func serveTestTunnel(h http.Handler, conn net.Conn, target string) {
	h.ServeHTTP(&hijackedResponseWriter{
		ResponseRecorder: httptest.NewRecorder(),
		conn:             conn,
		rw:               bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn)),
	}, httptest.NewRequest(http.MethodConnect, target, nil))
}

func tcpPeer(t *testing.T, serve func(net.Conn) error) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				err = nil
			}
			done <- err
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		done <- serve(conn)
	}()
	t.Cleanup(func() {
		listener.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("TCP peer: %v", err)
			}
		case <-time.After(6 * time.Second):
			t.Error("TCP peer did not stop")
		}
	})
	return listener.Addr().String()
}

func tcpPair(t *testing.T) (*net.TCPConn, *net.TCPConn) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.DialTimeout("tcp", listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	server, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	client.SetDeadline(time.Now().Add(5 * time.Second))
	server.SetDeadline(time.Now().Add(5 * time.Second))
	return server.(*net.TCPConn), client.(*net.TCPConn)
}

func waitTunnel(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("tunnel did not stop")
	}
}

func readSetupRequest(conn net.Conn, scheme string) (io.Reader, error) {
	switch scheme {
	case "https":
		var record [5]byte
		if _, err := io.ReadFull(conn, record[:]); err != nil {
			return nil, err
		}
		if record[0] != 22 {
			return nil, errors.New("expected a TLS handshake record")
		}
		// Прочитываем ClientHello, но не отправляем ответ.
		_, err := io.CopyN(io.Discard, conn, int64(binary.BigEndian.Uint16(record[3:])))
		return conn, err
	case "socks5":
		var greeting [3]byte
		if _, err := io.ReadFull(conn, greeting[:]); err != nil {
			return nil, err
		}
		if greeting != [3]byte{5, 1, 0} {
			return nil, errors.New("expected a SOCKS5 greeting without authentication")
		}
		return conn, nil
	default:
		reader := bufio.NewReader(conn)
		_, err := http.ReadRequest(reader)
		return reader, err
	}
}
