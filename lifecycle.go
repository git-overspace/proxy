package proxy

import (
	"context"

	"git.overspace/utils/lifecycle"
)

// Close немедленно освобождает ресурсы компонента.
func (c *component) Close() error {
	return c.lifeCycle.Close(c.resources...)
}

// Shutdown завершает работу компонента с ожиданием текущих операций.
func (c *component) Shutdown(ctx context.Context) error {
	err := c.lifeCycle.Shutdown(ctx, c.resources...)
	if !lifecycle.IsShutdownTimeout(err) {
		return err
	}
	return nil
}
