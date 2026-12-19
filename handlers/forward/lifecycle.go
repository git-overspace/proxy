package forward

import (
	"context"
	"errors"
	"net"
)

// Abort прерывает WebSocket-сеансы и закрывает простаивающие исходящие соединения,
// не дожидаясь завершения текущих запросов.
func (c *component) Abort() error {
	c.once.Do(func() {
		close(c.closing)
	})
	return c.stop(true)
}

// Shutdown освобождает свободные исходящие соединения и ожидает их завершения до отмены контекста.
func (c *component) Shutdown(ctx context.Context) error {
	c.once.Do(func() {
		close(c.closing)
	})
	err := c.stop(false)
	done := c.done
	select {
	case <-done:
		return err
	case <-ctx.Done():
		select {
		case <-done:
			return err
		default:
		}
		return errors.Join(err, ctx.Err(), c.stop(true))
	}
}

// stop запрещает регистрацию запросов и освобождает пул соединений.
// При force также отменяет активные запросы и закрывает захваченные сокеты.
func (c *component) stop(force bool) error {
	c.mu.Lock()
	if c.done == nil {
		c.done = make(chan struct{})
		if len(c.requests) == 0 {
			close(c.done)
		}
	}
	var active []request
	if force {
		// Снимок нужен, чтобы не держать mu при отмене запросов и закрытии сокетов.
		active = make([]request, 0, len(c.requests))
		for req := range c.requests {
			active = append(active, *req)
		}
	}
	c.mu.Unlock()
	c.transport.CloseIdleConnections()

	var errs []error
	for _, req := range active {
		req.cancel()
		if req.conn == nil {
			continue
		}
		if err := req.conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// release исключает закончившийся запрос из реестра и завершает ожидание остановки,
// если после него активных запросов не осталось.
func (c *component) release(req *request) {
	c.mu.Lock()
	delete(c.requests, req)
	done := c.done
	last := len(c.requests) == 0
	c.mu.Unlock()
	if done != nil && last {
		// Последний запрос мог вернуть соединение в пул уже после начала остановки.
		c.transport.CloseIdleConnections()
		close(done)
	}
}
