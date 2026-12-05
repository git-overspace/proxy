package proxy

import (
	"context"
	"errors"
	"net"
	"net/http"

	"git.overspace/utils/lifecycle"
)

// Server объединяет HTTP-сервер и управление остановкой его обработчика.
type Server struct {
	// Server задаёт параметры и состояние HTTP-сервера.
	http.Server
	lifeCycle lifecycle.LifeCycle
}

// AsyncServe запускает приём запросов на заданном адресе в отдельной гороутине.
// Возвращённый канал передаёт ошибки и закрывается после завершения метода.
func (s *Server) AsyncServe(listener net.Listener) <-chan error {
	ch := make(chan error, 16)

	go func() {
		defer listener.Close()
		if err := s.Serve(listener); err != nil &&
			!errors.Is(err, http.ErrServerClosed) {
			ch <- err
		}
		close(ch)
	}()

	return ch
}

// Close немедленно закрывает HTTP-сервер и поддерживающий остановку обработчик.
func (s *Server) Close() error {
	if closable, ok := s.Handler.(lifecycle.Closable); ok {
		return s.lifeCycle.Close(&s.Server, closable)
	}
	return s.lifeCycle.Close(&s.Server)
}

// Shutdown ожидает завершения HTTP-сервера и поддерживающего остановку обработчика.
func (s *Server) Shutdown(ctx context.Context) error {
	if closable, ok := s.Handler.(lifecycle.Closable); ok {
		return s.lifeCycle.Shutdown(ctx, &s.Server, closable)
	}
	return s.lifeCycle.Shutdown(ctx, &s.Server)
}
