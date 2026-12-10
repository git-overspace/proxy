package handler

import (
	"context"
	"errors"
	"sync"

	"git.overspace/utils/lifecycle"
)

func (h *handler) handlers() handlerGroup {
	var handlers handlerGroup
	for _, route := range h.routes {
		if closable, ok := route.connectHandler.(lifecycle.Closable); ok {
			handlers = append(handlers, closable)
		}
		if closable, ok := route.forwardHandler.(lifecycle.Closable); ok {
			handlers = append(handlers, closable)
		}
	}
	return handlers
}

// Close немедленно закрывает обработку HTTP-proxy запросов.
func (h *handler) Close() error {
	return h.lifeCycle.Close(h.handlers())
}

// Shutdown инициирует завершение и ожидает закрытия обработчика HTTP-proxy запросов.
func (h *handler) Shutdown(ctx context.Context) error {
	err := h.lifeCycle.Shutdown(ctx, h.handlers())
	if !lifecycle.IsShutdownTimeout(err) {
		return err
	}
	return nil
}

// Close принудительно останавливает все обработчики маршрутов.
func (h handlerGroup) Close() error {
	errs := make([]error, 0, len(h))
	for _, handler := range h {
		errs = append(errs, handler.Close())
	}
	return errors.Join(errs...)
}

// Shutdown начинает остановку всех обработчиков, не дожидаясь завершения предыдущих.
func (h handlerGroup) Shutdown(ctx context.Context) error {
	errs := make([]error, len(h))
	var pending sync.WaitGroup
	for i, handler := range h {
		pending.Go(func() { errs[i] = handler.Shutdown(ctx) })
	}
	pending.Wait()
	return errors.Join(errs...)
}
