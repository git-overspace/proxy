package proxy

import (
	"context"
	"errors"
	"net/http"
	"testing"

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
	h := &component{lifeCycle: lifecycle.New(), forwardHandler: forward, connectHandler: connect}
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
			h := &component{lifeCycle: lifecycle.New(), forwardHandler: forward, connectHandler: connect}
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
