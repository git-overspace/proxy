package proxy

import (
	"net"
	"net/http"

	"git.overspace/utils/lifecycle"
)

// Handler интерфейс обработчика HTTP-прокси запросов.
type Handler interface {
	http.Handler
	lifecycle.Closable
}

// Proxy интерфейс прокси сервера.
type Proxy interface {
	lifecycle.Closable

	// AsyncServe запускает приём запросов в отдельных гороутинах на заданных слушателях.
	// Канал передаёт ошибки обслуживания и закрывается после остановки всех переданных слушателей.
	AsyncServe(listener net.Listener, listeners ...net.Listener) <-chan error
}

// HandlerFactory создает обработчик HTTP-proxy запросов.
type HandlerFactory func() (Handler, error)
