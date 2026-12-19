package tunnel

import (
	"context"
	"errors"
	"net"
)

// Abort прерывает установление и работу туннелей без ожидания завершения обмена.
func (c *component) Abort() error {
	c.once.Do(func() {
		close(c.closing)
	})
	return c.stop(true)
}

// Shutdown отменяет установление новых туннелей и ожидает действующие до отмены контекста.
func (c *component) Shutdown(ctx context.Context) error {
	c.once.Do(func() {
		close(c.closing)
	})
	err := c.stop(false)
	select {
	case <-c.done:
		return err
	case <-ctx.Done():
		select {
		case <-c.done:
			return err
		default:
		}
		return errors.Join(err, ctx.Err(), c.stop(true))
	}
}

// stop запрещает новые туннели и прерывает незавершённое установление.
// При force также закрывает сокеты уже установленных туннелей.
func (c *component) stop(force bool) error {
	c.mu.Lock()
	if !c.stopping {
		c.stopping = true
		if len(c.sessions) == 0 {
			close(c.done)
		}
	}
	var conns []net.Conn
	for s := range c.sessions {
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
	c.mu.Unlock()

	// Закрытие сокетов выполняется вне блокировки реестра.
	var errs []error
	for _, conn := range conns {
		if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// remove освобождает запись о туннеле и будит ожидающих, когда остановленный
// обработчик больше не владеет ни одним сеансом.
func (c *component) remove(s *session) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.sessions, s)
	if c.stopping && len(c.sessions) == 0 {
		close(c.done)
	}
}
