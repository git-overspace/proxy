package selective

import (
	"context"
	"errors"
	"sync"

	"git.overspace/lifecycle"
)

func (h *handler) beginStop() []lifecycle.Closable {
	h.mu.Lock()
	defer h.mu.Unlock()

	select {
	case <-h.closing:
	default:
		close(h.closing)
	}
	result := make([]lifecycle.Closable, 0, 2*len(h.handlerGroups))
	for _, group := range h.handlerGroups {
		result = append(result, group.connectHandler, group.forwardHandler)
	}
	return result
}

// Abort implements [proxy.Handler].
func (h *handler) Abort() error {
	var err error
	for _, item := range h.beginStop() {
		err = errors.Join(err, item.Abort())
	}
	return err
}

// Shutdown implements [proxy.Handler].
func (h *handler) Shutdown(ctx context.Context) error {
	closable := h.beginStop()
	errs := make([]error, len(closable))
	var pending sync.WaitGroup
	for i, item := range closable {
		pending.Go(func() { errs[i] = item.Shutdown(ctx) })
	}
	pending.Wait()
	return errors.Join(errs...)
}
