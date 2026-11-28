package proxy

import (
	"context"

	"git.overspace/utils/lifecycle"
)

// Close немедленно освобождает ресурсы компонента.
func (c *component) Close() error {
	return c.lifeCycle.Close(c.forwardHandler, c.connectHandler)
}

// Shutdown завершает работу компонента с ожиданием текущих операций.
func (c *component) Shutdown(ctx context.Context) error {
	err := c.lifeCycle.Shutdown(ctx, c.forwardHandler, c.connectHandler)
	if !lifecycle.IsShutdownTimeout(err) {
		return err
	}
	return nil
}
