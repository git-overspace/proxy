package proxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"

	"git.overspace/utils/lifecycle"
	"git.overspace/utils/log"
)

type server struct {
	httpServer *http.Server
	listeners  sync.Map
	lc         lifecycle.LifeCycle
	log        log.Logger
}

// New создает экземпляр HTTP-proxy сервера.
func New(proxyFactory HandlerFactory, logger log.Logger, options ...Option) (Proxy, error) {
	opts := applyOptions(options...)
	proxyHandler, err := proxyFactory()
	if err != nil {
		return nil, fmt.Errorf("proxy handler: %w", err)
	}

	httpServer := opts.httpServer
	if httpServer == nil {
		httpServer = defaultHttpServer()
	}
	httpServer.Handler = proxyHandler
	httpServer.ErrorLog = log.ErrorLog(logger)

	return &server{
		log:        log.Safe(logger),
		httpServer: httpServer,
	}, nil
}

// AsyncServe запускает приём запросов в отдельных гороутинах на заданных слушателях.
// Возвращённый канал передаёт ошибки. Канал закрывается после завершения обслуживания 
// на всех переданных слушателях.
func (s *server) AsyncServe(listener net.Listener, listeners ...net.Listener) <-chan error {
	var serving sync.WaitGroup
	errCh := make(chan error, 1+len(listeners))

	serve := func(listener net.Listener) {
		s.listeners.Store(listener, struct{}{})

		// Запуск прослушивания на адресе в отдельной гороутине.
		serving.Go(func() {
			defer s.listeners.Delete(listener)

			s.log.Printf("Establishing listening on %s", listener.Addr().String())
			if err := s.httpServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				// TODO: s.logger.Errorf("Fail listening on %s; %v", listener.Addr().String(), err)
				errCh <- fmt.Errorf("ingress: %w", err)
			}
		})
	}

	serve(listener)
	for _, listener := range listeners {
		serve(listener)
	}

	go func() {
		serving.Wait()
		close(errCh)
	}()

	return errCh
}

// Close немедленно закрывает HTTP-proxy сервер.
func (s *server) Close() error {
	handler, _ := s.httpServer.Handler.(lifecycle.Closable)
	return s.lc.Close(s.httpServer, handler)
}

// Shutdown инициирует завершение и ожидает закрытия HTTP-proxy сервера пока не отменен.
func (s *server) Shutdown(ctx context.Context) error {
	handler, _ := s.httpServer.Handler.(lifecycle.Closable)
	err := s.lc.Shutdown(ctx, s.httpServer, handler)
	if !lifecycle.IsShutdownTimeout(err) {
		return err
	}
	return nil
}
