package handler

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"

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
	h := &handler{handlerGroup: handlerGroup{forwardHandler: forward, connectHandler: connect}}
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
			h := &handler{handlerGroup: handlerGroup{forwardHandler: forward, connectHandler: connect}}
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

func TestShutdownStartsAndWaitsForBothHandlers(t *testing.T) {
	for first, name := range []string{"forward finishes first", "tunnel finishes first"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				release := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
				forward := &waitingHandler{started: make(chan struct{}), release: release[0]}
				connect := &waitingHandler{started: make(chan struct{}), release: release[1]}
				h := &handler{handlerGroup: handlerGroup{forwardHandler: forward, connectHandler: connect}}
				stopped := make(chan error, 1)
				go func() { stopped <- h.Shutdown(ctx) }()

				synctest.Wait()
				for _, started := range []<-chan struct{}{forward.started, connect.started} {
					select {
					case <-started:
					default:
						t.Fatal("an active handler prevented the other from starting shutdown")
					}
				}

				close(release[first])
				synctest.Wait()
				select {
				case err := <-stopped:
					t.Fatalf("Shutdown returned %v while one handler was still active", err)
				default:
				}

				close(release[1-first])
				synctest.Wait()
				select {
				case err := <-stopped:
					if err != nil {
						t.Fatal(err)
					}
				default:
					t.Fatal("Shutdown did not return after both handlers finished")
				}
			})
		})
	}
}
