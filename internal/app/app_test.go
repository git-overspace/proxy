package app

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestRunServesRequestsUntilContextCancellation(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.IsAbs() || r.URL.Host != "example.test" || r.URL.Path != "/resource" {
			t.Errorf("upstream URL = %q, want http://example.test/resource", r.URL)
		}
		io.WriteString(w, "upstream response")
	}))
	defer upstream.Close()
	deadline, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	ctx, cancel := context.WithCancel(deadline)
	defer cancel()
	output := logOutput(make(chan string, 2))
	logger := log.New(output, "", 0)
	cfg := &Config{}
	cfg.Address = "127.0.0.1:0"
	cfg.Proxy.Rules = map[string]string{"example.test": "PROXY=" + upstream.URL}
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg, logger) }()

	var address string
	select {
	case line := <-output:
		var found bool
		address, found = strings.CutPrefix(strings.TrimSpace(line), "Establishing listening on ")
		if !found {
			t.Fatalf("expected listener address, got %q", line)
		}
	case err := <-done:
		t.Fatalf("Run() returned before startup: %v", err)
	case <-deadline.Done():
		t.Fatal("listener did not start")
	}

	client := &http.Client{Transport: &http.Transport{
		Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: address}),
	}}
	defer client.CloseIdleConnections()
	request, err := http.NewRequestWithContext(deadline, http.MethodGet, "http://example.test/resource", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, readErr := io.ReadAll(response.Body)
	response.Body.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if response.StatusCode != http.StatusOK || string(body) != "upstream response" {
		t.Errorf("proxy response = %d %q, want 200 with upstream body", response.StatusCode, body)
	}
	select {
	case err := <-done:
		t.Fatalf("Run() returned before cancellation: %v", err)
	default:
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() after cancellation: %v", err)
		}
	case <-deadline.Done():
		t.Fatal("Run() did not return after cancellation")
	}
}

func TestRunRejectsInvalidAddress(t *testing.T) {
	logger := log.New(io.Discard, "", 0)
	for _, address := range []string{"", "127.0.0.1"} {
		cfg := &Config{}
		cfg.Address = address
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		err := Run(ctx, cfg, logger)
		cancel()
		if err == nil || !strings.HasPrefix(err.Error(), "config: ") {
			t.Errorf("Run() with address %q = %v, want configuration error", address, err)
		}
	}
}

func TestRunReportsListenFailure(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	cfg := &Config{}
	cfg.Address = listener.Addr().String()
	err = Run(t.Context(), cfg, log.New(io.Discard, "", 0))
	var listenErr *net.OpError
	if !errors.As(err, &listenErr) || listenErr.Op != "listen" {
		t.Errorf("Run() = %v, want a listen error", err)
	}
}

type logOutput chan string

func (output logOutput) Write(message []byte) (int, error) {
	select {
	case output <- string(message):
	default:
	}
	return len(message), nil
}
