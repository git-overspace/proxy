package handler

import (
	"context"
	"errors"
	"sync"

	"git.overspace/utils/lifecycle"
)

func (h *handler) getClosable() []lifecycle.Closable {
	result := []lifecycle.Closable{}
	h.handlerGroups.Range(func(key, value any) bool {
		if hg, ok := value.(handlerGroup); ok {
			result = append(result, hg.connectHandler)
			result = append(result, hg.forwardHandler)
		}
		return true
	})
	return result
}

// Close implements [proxy.Handler].
func (h *handler) Close() error {
	var err error
	for _, item := range h.getClosable() {
		err = errors.Join(err, item.Close())
	}
	return err
}

// Shutdown implements [proxy.Handler].
func (h *handler) Shutdown(ctx context.Context) error {
	closable := h.getClosable()
	errs := make([]error, len(closable))
	var pending sync.WaitGroup
	for i, handler := range closable {
		pending.Go(func() { errs[i] = handler.Shutdown(ctx) })
	}
	pending.Wait()
	return errors.Join(errs...)
}
