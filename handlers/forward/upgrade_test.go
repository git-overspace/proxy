package forward

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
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

func TestForwardRejectsUnexpectedUpstreamSwitch(t *testing.T) {
	for _, test := range []struct {
		name             string
		requestedUpgrade string
		upstreamUpgrade  string
	}{
		{name: "unsolicited WebSocket upgrade", upstreamUpgrade: "websocket"},
		{name: "different upstream protocol", requestedUpgrade: "websocket", upstreamUpgrade: "h2c"},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := New(time.Second, 0, nil, log.New(io.Discard, "", 0)).(*component)
			defer h.Abort()
			h.Transport = roundTripperFunc(func(request *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusSwitchingProtocols,
					Header:     http.Header{"Upgrade": {test.upstreamUpgrade}},
					Body:       http.NoBody,
					Request:    request,
				}, nil
			})
			request := httptest.NewRequest(http.MethodGet, "http://example.test/", nil)
			if test.requestedUpgrade != "" {
				request.Header.Set("Connection", "Upgrade")
				request.Header.Set("Upgrade", test.requestedUpgrade)
			}
			response := httptest.NewRecorder()
			h.ServeHTTP(response, request)
			if response.Code != http.StatusBadGateway || response.Header().Get("Upgrade") != "" {
				t.Errorf("response = %d, Upgrade = %q; want 502 without an upgrade", response.Code, response.Header().Get("Upgrade"))
			}
		})
	}
}

func TestUpgradeHijackDuringShutdown(t *testing.T) {
	h := New(time.Second, 0, nil, log.Default()).(*component)
	client, peer := net.Pipe()
	defer client.Close()
	defer peer.Close()
	if err := peer.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	started, resume := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(resume) })
	_, cancelRequest := context.WithCancel(t.Context())
	defer cancelRequest()
	active := &request{cancel: cancelRequest}
	h.requests[active] = struct{}{}
	w := &upgradeWriter{owner: h, request: active, ResponseWriter: &delayedUpgradeWriter{
		conn: client, started: started, resume: resume,
	}}
	hijacked := make(chan error, 1)
	go func() {
		defer h.release(active)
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
	go func() { closed <- h.Abort() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("Abort: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("Abort blocked during hijacking")
	}
	resume <- struct{}{}
	select {
	case err := <-hijacked:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Fatalf("hijack after Shutdown = %v, want ErrServerClosed", err)
		}
	case <-ctx.Done():
		t.Fatal("hijacking did not finish")
	}
	if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("late hijacked connection read = %v, want EOF", err)
	}
	if _, _, err := w.Hijack(); !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("new hijack after Shutdown = %v, want ErrServerClosed", err)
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
