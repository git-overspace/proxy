package tunnel

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

func pipeRelay(t *testing.T, idleTimeout time.Duration) (net.Conn, net.Conn, <-chan struct{}) {
	t.Helper()
	client, user := net.Pipe()
	remote, target := net.Pipe()
	for _, conn := range []net.Conn{client, user, remote, target} {
		t.Cleanup(func() { conn.Close() })
		conn.SetDeadline(time.Now().Add(5 * time.Second))
	}
	h := &component{idleTimeout: idleTimeout}
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.relay(client, remote, client, remote)
	}()
	return user, target, done
}

func transfer(t *testing.T, from, to net.Conn, payload string) {
	t.Helper()
	written := make(chan error, 1)
	go func() {
		_, err := io.WriteString(from, payload)
		written <- err
	}()
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(to, got); err != nil {
		t.Fatal(err)
	}
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	if string(got) != payload {
		t.Fatalf("relay data = %q, want %q", got, payload)
	}
}

func TestRelayBidirectional(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second} {
		t.Run(timeout.String(), func(t *testing.T) {
			user, target, done := pipeRelay(t, timeout)
			transfer(t, user, target, "client to remote")
			transfer(t, target, user, "remote to client")
			user.Close()
			waitTunnel(t, done)
			var data [1]byte
			if _, err := target.Read(data[:]); err == nil {
				t.Error("remote connection remains open")
			}
		})
	}
}

func TestRelayIdleTimeout(t *testing.T) {
	user, target, done := pipeRelay(t, 100*time.Millisecond)
	waitTunnel(t, done)
	for _, conn := range []net.Conn{user, target} {
		var data [1]byte
		if _, err := conn.Read(data[:]); err == nil {
			t.Error("idle connection remains open")
		}
	}
}

func TestRelayActivityResetsIdleTimeout(t *testing.T) {
	for _, direction := range []string{"client", "remote"} {
		t.Run(direction, func(t *testing.T) {
			user, target, done := pipeRelay(t, 300*time.Millisecond)
			from, to := user, target
			if direction == "remote" {
				from, to = target, user
			}
			for range 8 {
				transfer(t, from, to, "active")
				time.Sleep(50 * time.Millisecond)
			}
			select {
			case <-done:
				t.Fatal("one-way traffic did not keep the tunnel alive")
			default:
			}
			waitTunnel(t, done)
		})
	}
}

func TestRelayBlockedWriteTimeout(t *testing.T) {
	user, _, done := pipeRelay(t, 100*time.Millisecond)
	if _, err := io.WriteString(user, "data that the target does not read"); err != nil {
		t.Fatal(err)
	}
	waitTunnel(t, done)
}

func TestRelayTCPHalfClose(t *testing.T) {
	client, user := tcpPair(t)
	remote, target := tcpPair(t)
	h := &component{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.relay(client, remote, client, remote)
	}()
	if _, err := io.WriteString(user, "complete request"); err != nil {
		t.Fatal(err)
	}
	if err := user.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	request, err := io.ReadAll(target)
	if err != nil || string(request) != "complete request" {
		t.Fatalf("half-closed request = %q, %v", request, err)
	}
	if _, err := io.WriteString(target, "response after request EOF"); err != nil {
		t.Fatal(err)
	}
	if err := target.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	response, err := io.ReadAll(user)
	if err != nil || string(response) != "response after request EOF" {
		t.Fatalf("half-closed response = %q, %v", response, err)
	}
	waitTunnel(t, done)
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, errors.New("read failed")
}

type failingCloseWriter struct{ net.Conn }

func (failingCloseWriter) CloseWrite() error { return errors.New("close write failed") }

func TestRelayCopyFailure(t *testing.T) {
	for _, failure := range []string{"read", "half close"} {
		t.Run(failure, func(t *testing.T) {
			client, user := net.Pipe()
			remote, target := net.Pipe()
			defer client.Close()
			defer user.Close()
			defer remote.Close()
			defer target.Close()
			var source io.Reader = failingReader{}
			if failure == "half close" {
				source = bytes.NewReader(nil)
				remote = failingCloseWriter{remote}
			}
			h := &component{}
			done := make(chan struct{})
			go func() {
				defer close(done)
				h.relay(client, remote, source, remote)
			}()
			waitTunnel(t, done)
		})
	}
}

type partialErrorWriter struct{}

func (partialErrorWriter) Write(p []byte) (int, error) {
	return len(p) / 2, io.ErrClosedPipe
}

func TestActivityWriterPreservesWriteResult(t *testing.T) {
	for _, withTimer := range []bool{false, true} {
		t.Run(fmt.Sprint(withTimer), func(t *testing.T) {
			var timer *time.Timer
			if withTimer {
				timer = time.NewTimer(time.Hour)
				defer timer.Stop()
			}
			w := activityWriter{writer: partialErrorWriter{}, timer: timer, timeout: time.Hour}
			for _, payload := range [][]byte{nil, []byte("partial write")} {
				n, err := w.Write(payload)
				if n != len(payload)/2 || !errors.Is(err, io.ErrClosedPipe) {
					t.Fatalf("write result = %d, %v", n, err)
				}
			}
		})
	}
}
