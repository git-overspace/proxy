package simple

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"git.overspace/utils/lifecycle"
)

type stoppingHandler struct {
	closeErr, shutdownErr     error
	closeCalls, shutdownCalls int
	ctx                       context.Context
}

func (*stoppingHandler) ServeHTTP(http.ResponseWriter, *http.Request) {}
func (h *stoppingHandler) Close() error {
	h.closeCalls++
	return h.closeErr
}
func (h *stoppingHandler) Shutdown(ctx context.Context) error {
	h.shutdownCalls++
	h.ctx = ctx
	return h.shutdownErr
}

func TestCloseStopsBothHandlersOnce(t *testing.T) {
	first, second := errors.New("forward close failed"), errors.New("tunnel close failed")
	forward := &stoppingHandler{closeErr: first}
	connect := &stoppingHandler{closeErr: second}
	h := &component{handlerGroup: handlerGroup{forwardHandler: forward, connectHandler: connect}}
	for range 2 {
		err := h.Close()
		if !errors.Is(err, first) || !errors.Is(err, second) {
			t.Fatalf("Close() = %v; want both errors", err)
		}
	}
	if forward.closeCalls != 1 || connect.closeCalls != 1 {
		t.Fatalf("Close calls = %d, %d; want 1, 1", forward.closeCalls, connect.closeCalls)
	}
}

func TestShutdownErrorPolicy(t *testing.T) {
	other := errors.New("shutdown failed")
	for _, tt := range []struct {
		name             string
		forward, connect error
		want             error
	}{
		{name: "success"},
		{name: "deadline", connect: context.DeadlineExceeded},
		{name: "named timeout", connect: lifecycle.ErrTimeoutExceeded},
		{name: "both timeouts", forward: context.DeadlineExceeded, connect: lifecycle.ErrTimeoutExceeded},
		{name: "cancellation", connect: context.Canceled, want: context.Canceled},
		{name: "mixed errors", forward: other, connect: context.DeadlineExceeded, want: other},
	} {
		t.Run(tt.name, func(t *testing.T) {
			forward := &stoppingHandler{shutdownErr: tt.forward}
			connect := &stoppingHandler{shutdownErr: tt.connect}
			h := &component{handlerGroup: handlerGroup{forwardHandler: forward, connectHandler: connect}}
			for range 2 {
				err := h.Shutdown(t.Context())
				if tt.want == nil && err != nil || tt.want != nil && !errors.Is(err, tt.want) {
					t.Fatalf("Shutdown() = %v, want %v", err, tt.want)
				}
			}
			if forward.shutdownCalls != 1 || connect.shutdownCalls != 1 || forward.ctx != t.Context() || connect.ctx != t.Context() {
				t.Fatal("Shutdown did not pass the context to both handlers exactly once")
			}
		})
	}
}

type waitingHandler struct {
	stoppingHandler
	started chan struct{}
	release <-chan struct{}
}

func (h *waitingHandler) Shutdown(ctx context.Context) error {
	close(h.started)
	select {
	case <-h.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestShutdownStartsBothHandlersBeforeWaiting(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	release := make(chan struct{})
	forward := &waitingHandler{started: make(chan struct{}), release: release}
	connect := &waitingHandler{started: make(chan struct{}), release: release}
	h := &component{handlerGroup: handlerGroup{forwardHandler: forward, connectHandler: connect}}
	stopped := make(chan error, 1)
	go func() { stopped <- h.Shutdown(ctx) }()
	for _, started := range []<-chan struct{}{forward.started, connect.started} {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("an active handler prevented the other from starting shutdown")
		}
	}
	close(release)
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("Shutdown did not return after both handlers finished")
	}
}
