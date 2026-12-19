package server

import (
	"context"
	"errors"

	"git.overspace/lifecycle"
)

// Abort прерывает работу компонента без ожидания завершения текущих операций.
func (c *component) Abort() error {
	handler, _ := c.httpServer.Handler.(lifecycle.Closable)
	return c.lifeCycle.Abort(httpServerCloser{c}, handler)
}

// Shutdown работа компонента переводится в режим завершения работы с ожиданием завершения
// текущих операций или отмены контекста.
func (c *component) Shutdown(ctx context.Context) error {
	handler, _ := c.httpServer.Handler.(lifecycle.Closable)
	return c.lifeCycle.AsyncShutdown(ctx, httpServerCloser{c}, handler)
}

// httpServerCloser адаптирует http.Server компонента под интерфейс [lifecycle.Closable].
type httpServerCloser struct{ component *component }

// Abort прерывает работу HTTP-сервера без ожидания завершения запросов.
func (s httpServerCloser) Abort() error {
	defer s.component.closeListeners()
	return s.component.httpServer.Close()
}

// Shutdown ждёт завершения запросов и прерывает оставшиеся при отмене контекста.
func (s httpServerCloser) Shutdown(ctx context.Context) error {
	// После остановки HTTP-сервера закрываем и слушатели, ещё не переданные в Serve.
	defer s.component.closeListeners()
	err := s.component.httpServer.Shutdown(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(err, ctxErr) {
		return errors.Join(err, s.component.httpServer.Close())
	}
	return err
}
