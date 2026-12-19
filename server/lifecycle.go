package server

import (
	"context"
	"errors"
)

// Abort прерывает работу компонента без ожидания завершения текущих операций.
func (c *component) Abort() error {
	defer c.closeListeners()

	return c.httpServer.Close()
}

// Shutdown работа компонента переводится в режим завершения работы с ожиданием завершения
// текущих операций или отмены контекста.
func (c *component) Shutdown(ctx context.Context) error {
	defer c.closeListeners()

	err := c.httpServer.Shutdown(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(err, ctxErr) {
		return errors.Join(err, c.Abort())
	}
	return err
}
