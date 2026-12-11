package forward

import (
	"context"
	"errors"
	"net"
)

// Close освобождает свободные исходящие соединения.
func (c *component) Close() error {
	c.upgradeMu.Lock()
	c.stopUpgrades()
	conns := make([]net.Conn, 0, len(c.upgrades))
	for upgrade := range c.upgrades {
		conns = append(conns, upgrade.conn)
	}
	c.upgradeMu.Unlock()
	c.transport.CloseIdleConnections()

	var errs []error
	for _, conn := range conns {
		if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Shutdown освобождает свободные исходящие соединения и ожидает их завершения до отмены контекста.
func (c *component) Shutdown(ctx context.Context) error {
	c.upgradeMu.Lock()
	done := c.stopUpgrades()
	c.upgradeMu.Unlock()
	c.transport.CloseIdleConnections()

	select {
	case <-done:
		return nil
	default:
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// stopUpgrades вызывается под upgradeMu и возвращает канал завершения сеансов.
func (c *component) stopUpgrades() <-chan struct{} {
	if c.upgradeDone == nil {
		c.upgradeDone = make(chan struct{})
		if len(c.upgrades) == 0 {
			close(c.upgradeDone)
		}
	}
	return c.upgradeDone
}
