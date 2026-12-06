package proxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"git.overspace/proxy/internal/utils"
	"git.overspace/utils/lifecycle"
	"git.overspace/utils/log"
)

type server struct {
	http.Server
	lc lifecycle.LifeCycle
}

// New создает экземпляр HTTP-proxy сервера.
func New(proxyFactory Factory, cf ConfigFactory, log log.Logger) (*server, error) {
	proxyHandler, err := proxyFactory(cf, log)
	if err != nil {
		return nil, fmt.Errorf("proxy handler: %w", err)
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	return &server{
		Server: http.Server{
			ReadHeaderTimeout: 500 * time.Millisecond,
			Handler:           proxyHandler,
			Protocols:         protocols,
			ErrorLog:          utils.StdLogger(log),
		},
	}, nil
}

// AsyncServe запускает приём запросов на заданном адресе в отдельной гороутине.
// Возвращённый канал передаёт ошибки и закрывается после завершения метода.
func (s *server) AsyncServe(listener net.Listener) <-chan error {
	ch := make(chan error, 16)

	go func() {
		if err := s.Serve(listener); err != nil &&
			!errors.Is(err, http.ErrServerClosed) {
			ch <- err
		}
		close(ch)
	}()

	return ch
}

// Close немедленно закрывает HTTP-proxy сервер.
func (s *server) Close() error {
	return s.lc.Close(&s.Server, s.Handler.(lifecycle.Closable))
}

// Shutdown инициирует завершение и ожидает закрытия HTTP-proxy сервера пока не отменен.
func (s *server) Shutdown(ctx context.Context) error {
	err := s.lc.Shutdown(ctx, &s.Server, s.Handler.(lifecycle.Closable))
	if !lifecycle.IsShutdownTimeout(err) {
		return err
	}
	return nil
}
