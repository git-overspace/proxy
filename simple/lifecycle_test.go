package simple

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"

	"git.overspace/lifecycle"
)

type stoppingHandler struct {
	abortErr      error
	abortCalls    int
	shutdownErr   error
	shutdownCalls int
	ctx           context.Context
}

func (*stoppingHandler) ServeHTTP(http.ResponseWriter, *http.Request) {}
func (*stoppingHandler) Done() <-chan error                           { return nil }

func (h *stoppingHandler) Abort() error {
	h.abortCalls++
	return h.abortErr
}

func (h *stoppingHandler) Shutdown(ctx context.Context) error {
	h.shutdownCalls++
	h.ctx = ctx
	return h.shutdownErr
}

func TestAbortStopsBothHandlersOnce(t *testing.T) {
	first, second := errors.New("forward abort failed"), errors.New("tunnel abort failed")
	forward := &stoppingHandler{abortErr: first}
	connect := &stoppingHandler{abortErr: second}
	h := &handler{forwardHandler: forward, connectHandler: connect, closing: make(chan error)}
	for range 2 {
		if err := h.Abort(); !errors.Is(err, first) || !errors.Is(err, second) {
			t.Fatalf("Abort() = %v; want both abort errors", err)
		}
	}
	for _, child := range []*stoppingHandler{forward, connect} {
		if child.abortCalls != 1 || child.shutdownCalls != 0 {
			t.Fatalf("Abort invoked child Abort %d times and Shutdown %d times; want 1 and 0", child.abortCalls, child.shutdownCalls)
		}
	}
}

func TestCanceledShutdownStopsBothHandlersOnce(t *testing.T) {
	first, second := errors.New("forward shutdown failed"), errors.New("tunnel abort failed")
	forward := &stoppingHandler{shutdownErr: first}
	connect := &stoppingHandler{abortErr: second}
	h := &handler{forwardHandler: forward, connectHandler: connect, closing: make(chan error)}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for range 2 {
		err := h.Shutdown(ctx)
		if !errors.Is(err, first) || !errors.Is(err, second) || !errors.Is(err, context.Canceled) {
			t.Fatalf("Shutdown() = %v; want both component errors and context.Canceled", err)
		}
	}
	for _, child := range []*stoppingHandler{forward, connect} {
		if child.shutdownCalls != 1 || child.ctx != ctx || child.abortCalls != 1 {
			t.Fatal("want one Shutdown with the canceled context and one Abort per handler")
		}
	}
}

func TestShutdownErrorPolicy(t *testing.T) {
	other := errors.New("shutdown failed")
	second := errors.New("another shutdown failed")
	for _, tt := range []struct {
		name             string
		forward, connect error
		want             []error
	}{
		{name: "success"},
		{name: "deadline", connect: context.DeadlineExceeded, want: []error{context.DeadlineExceeded}},
		{name: "cancellation", connect: context.Canceled, want: []error{context.Canceled}},
		{name: "mixed errors", forward: other, connect: second, want: []error{other, second}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			forward := &stoppingHandler{shutdownErr: tt.forward}
			connect := &stoppingHandler{shutdownErr: tt.connect}
			h := &handler{forwardHandler: forward, connectHandler: connect, closing: make(chan error)}
			for range 2 {
				err := h.Shutdown(t.Context())
				if len(tt.want) == 0 && err != nil {
					t.Fatalf("Shutdown() = %v, want nil", err)
				}
				for _, want := range tt.want {
					if !errors.Is(err, want) {
						t.Errorf("Shutdown() = %v, want it to contain %v", err, want)
					}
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
	id      int
	started chan<- int
	release <-chan struct{}
}

func (h *waitingHandler) Shutdown(ctx context.Context) error {
	h.started <- h.id
	select {
	case <-h.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestShutdownWaitsForBothHandlers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		started := make(chan int, 2)
		release := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
		forward := &waitingHandler{id: 0, started: started, release: release[0]}
		connect := &waitingHandler{id: 1, started: started, release: release[1]}
		h := &handler{forwardHandler: forward, connectHandler: connect, closing: make(chan error)}
		done := h.Done()
		stopped := make(chan error, 1)
		go func() { stopped <- h.Shutdown(ctx) }()

		synctest.Wait()
		var first int
		select {
		case first = <-started:
		default:
			t.Fatal("neither handler started shutdown")
		}
		select {
		case <-done:
		default:
			t.Error("Done() is still open after shutdown started")
		}

		waitingCtx, cancelWait := context.WithCancel(t.Context())
		cancelWait()
		if err := h.Shutdown(waitingCtx); !errors.Is(err, context.Canceled) || !errors.Is(err, lifecycle.ErrShutdownInProgress) {
			t.Fatalf("waiting Shutdown = %v, want context.Canceled and ErrShutdownInProgress", err)
		}

		close(release[first])
		synctest.Wait()
		select {
		case err := <-stopped:
			t.Fatalf("Shutdown returned %v while one handler was still active", err)
		default:
		}
		select {
		case second := <-started:
			if second == first {
				t.Fatal("Shutdown invoked the same handler twice")
			}
		default:
			t.Fatal("the second handler did not start shutdown")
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
}
