package selective

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"
	"time"
)

type lifecycleHandler struct {
	close    func() error
	shutdown func(context.Context) error
}

func (lifecycleHandler) ServeHTTP(http.ResponseWriter, *http.Request) {}
func (h lifecycleHandler) Close() error                               { return h.close() }
func (h lifecycleHandler) Shutdown(ctx context.Context) error         { return h.shutdown(ctx) }

func TestShutdownStartsEveryRouteBeforeWaiting(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started := make(chan context.Context, 4)
	release := make(chan struct{})
	newHandler := func(err error) lifecycleHandler {
		return lifecycleHandler{shutdown: func(ctx context.Context) error {
			started <- ctx
			select {
			case <-release:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		}}
	}
	forwardErr := errors.New("forward shutdown failed")
	connectErr := errors.New("connect shutdown failed")
	c := component{routes: map[*url.URL]route{
		nil: {forwardHandler: newHandler(forwardErr), connectHandler: newHandler(nil)},
		{Host: "proxy.test:3128"}: {
			forwardHandler: newHandler(nil), connectHandler: newHandler(connectErr),
		},
	}}

	done := make(chan error, 1)
	go func() { done <- c.Shutdown(ctx) }()
	for range cap(started) {
		select {
		case got := <-started:
			if got != ctx {
				t.Error("handler received a different shutdown context")
			}
		case <-ctx.Done():
			t.Fatal("not all handlers started shutdown before waiting")
		}
	}
	close(release)
	select {
	case err := <-done:
		if !errors.Is(err, forwardErr) || !errors.Is(err, connectErr) {
			t.Fatalf("Shutdown() = %v, want both route errors", err)
		}
	case <-ctx.Done():
		t.Fatal("Shutdown() did not finish after releasing the handlers")
	}
	if err := c.Shutdown(ctx); !errors.Is(err, forwardErr) || !errors.Is(err, connectErr) || len(started) != 0 {
		t.Fatalf("repeated Shutdown() = %v, started %d additional handlers", err, len(started))
	}
}

func TestCloseStopsEveryRouteOnce(t *testing.T) {
	var calls [4]int
	forwardErr := errors.New("forward close failed")
	connectErr := errors.New("connect close failed")
	newHandler := func(index int, err error) lifecycleHandler {
		return lifecycleHandler{close: func() error {
			calls[index]++
			return err
		}}
	}
	c := component{routes: map[*url.URL]route{
		nil: {forwardHandler: newHandler(0, forwardErr), connectHandler: newHandler(1, nil)},
		{Host: "proxy.test:3128"}: {
			forwardHandler: newHandler(2, nil), connectHandler: newHandler(3, connectErr),
		},
	}}
	for range 2 {
		if err := c.Close(); !errors.Is(err, forwardErr) || !errors.Is(err, connectErr) {
			t.Fatalf("Close() = %v, want both route errors", err)
		}
	}
	if want := [4]int{1, 1, 1, 1}; calls != want {
		t.Fatalf("Close() call counts = %v, want %v", calls, want)
	}
}
