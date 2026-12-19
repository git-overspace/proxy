package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"

	"git.overspace/lifecycle"
	"git.overspace/utils/log"
	"git.overspace/utils/opts"
	"golang.org/x/sync/errgroup"
)

// Server определяет интерфейс основного сервера приложения.
type Server interface {
	lifecycle.Closable

	// AsyncServe запускает приём запросов в отдельных гороутинах на заданных слушателях.
	// Возвращённый канал передаёт ошибки. Канал закрывается после завершения обслуживания
	// на всех переданных слушателях.
	AsyncServe(listener net.Listener, listeners ...net.Listener) <-chan error
}

type component struct {
	lifeCycle   lifecycle.Closer
	httpServer  http.Server
	listeners   sync.Map
	onListening []func(addr net.Addr)
}

// New создает экземпляр основного сервера приложения.
func New(handler http.Handler, logger log.Logger, options ...Option) (Server, error) {
	opts := opts.Apply(options...)
	return &component{
		httpServer: http.Server{
			Handler:  handler,
			ErrorLog: log.ErrorLog(logger),
		},
		onListening: opts.onListening,
	}, nil
}

// AsyncServe запускает приём запросов в отдельных гороутинах на заданных слушателях.
// Возвращённый канал передаёт ошибки. Канал закрывается после завершения обслуживания
// на всех переданных слушателях.
func (c *component) AsyncServe(listener net.Listener, listeners ...net.Listener) <-chan error {
	serving, ctx := errgroup.WithContext(context.Background())
	errCh := make(chan error, 1)

	serve := func(listener net.Listener) {
		c.listeners.Store(listener, struct{}{})

		// Запуск прослушивания на адресе в отдельной гороутине.
		serving.Go(func() error {
			defer c.listeners.Delete(listener)
			stopClosing := context.AfterFunc(ctx, func() { _ = listener.Close() })
			defer stopClosing()

			for _, e := range c.onListening {
				e(listener.Addr())
			}
			err := c.httpServer.Serve(listener)
			if err == nil || errors.Is(err, http.ErrServerClosed) || ctx.Err() != nil {
				return nil
			}
			return err
		})
	}

	serve(listener)
	for _, listener := range listeners {
		serve(listener)
	}

	go func() {
		if err := serving.Wait(); err != nil {
			errCh <- err
		}
		close(errCh)
	}()

	return errCh
}

func (c *component) closeListeners() {
	c.listeners.Range(func(key, _ any) bool {
		if listener, ok := key.(net.Listener); ok {
			listener.Close()
		}
		return true
	})
}
