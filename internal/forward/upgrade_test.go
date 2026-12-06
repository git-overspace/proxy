package forward

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestForwardWebSocket(t *testing.T) {
	ctx, _, client, reader, backendDone := openWebSocket(t)
	checkWebSocketEcho(t, client, reader)
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	checkUpgradeBackendClosed(t, ctx, backendDone)
}

func TestUpgradeHijackDuringClose(t *testing.T) {
	h := New(time.Second, 0, nil, nil).(*component)
	client, peer := net.Pipe()
	defer client.Close()
	defer peer.Close()
	if err := peer.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	started, resume := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(resume) })
	w := &upgradeWriter{owner: h, ResponseWriter: &delayedUpgradeWriter{
		conn: client, started: started, resume: resume,
	}}
	hijacked := make(chan error, 1)
	go func() {
		defer w.release()
		_, _, err := w.Hijack()
		hijacked <- err
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("hijacking did not start")
	}
	closed := make(chan error, 1)
	go func() { closed <- h.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("Close blocked during hijacking")
	}
	resume <- struct{}{}
	select {
	case err := <-hijacked:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Fatalf("hijack after Close = %v, want ErrServerClosed", err)
		}
	case <-ctx.Done():
		t.Fatal("hijacking did not finish")
	}
	if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("late hijacked connection read = %v, want EOF", err)
	}
	if _, _, err := w.Hijack(); !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("new hijack after Close = %v, want ErrServerClosed", err)
	}
}

type delayedUpgradeWriter struct {
	http.ResponseWriter
	conn    net.Conn
	started chan struct{}
	resume  <-chan struct{}
}

func (w *delayedUpgradeWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	close(w.started)
	<-w.resume
	return w.conn, nil, nil
}
