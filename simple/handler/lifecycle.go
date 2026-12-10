package handler

import (
	"context"
	"errors"

	"git.overspace/utils/lifecycle"
)

// Close немедленно закрывает обработку HTTP-proxy запросов.
func (h *handler) Close() error {
	return h.lifeCycle.Close(h.handlerGroup)
}

// Shutdown инициирует завершение и ожидает закрытия обработчика HTTP-proxy запросов.
func (h *handler) Shutdown(ctx context.Context) error {
	err := h.lifeCycle.Shutdown(ctx, h.handlerGroup)
	if !lifecycle.IsShutdownTimeout(err) {
		return err
	}
	return nil
}

// Close принудительно останавливает оба обработчика.
func (h handlerGroup) Close() error {
	return errors.Join(h.forwardHandler.Close(), h.connectHandler.Close())
}

// Shutdown останавливает оба обработчика, не откладывая остановку одного до завершения другого.
func (h handlerGroup) Shutdown(ctx context.Context) error {
	forwardDone := make(chan error, 1)
	go func() { forwardDone <- h.forwardHandler.Shutdown(ctx) }()
	connectErr := h.connectHandler.Shutdown(ctx)
	return errors.Join(<-forwardDone, connectErr)
}
