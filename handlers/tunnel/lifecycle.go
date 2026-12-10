package tunnel

import (
	"context"
	"errors"
	"net"
)

// Close запрещает новые туннели и немедленно закрывает соединения без ожидания обработчиков.
func (h *component) Close() error {
	return h.stop(true)
}

// Shutdown отменяет установление новых туннелей и ожидает действующие до отмены контекста.
func (h *component) Shutdown(ctx context.Context) error {
	err := h.stop(false)
	select {
	case <-h.done:
		return err
	case <-ctx.Done():
		if err != nil {
			return errors.Join(err, ctx.Err())
		}
		return ctx.Err()
	}
}

func (h *component) stop(force bool) error {
	h.mu.Lock()
	if !h.stopping {
		h.stopping = true
		if len(h.sessions) == 0 {
			close(h.done)
		}
	}
	var conns []net.Conn
	for s := range h.sessions {
		if !force && s.cancel == nil {
			continue
		}
		if s.cancel != nil {
			s.cancel()
		}
		if s.client != nil {
			conns = append(conns, s.client)
		}
		if s.remote != nil {
			conns = append(conns, s.remote)
		}
	}
	h.mu.Unlock()

	// Закрытие сокетов выполняется вне блокировки реестра.
	var errs []error
	for _, conn := range conns {
		if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (h *component) remove(s *session) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.sessions, s)
	if h.stopping && len(h.sessions) == 0 {
		close(h.done)
	}
}
