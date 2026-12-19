package proxy

import (
	"net/http"

	"git.overspace/lifecycle"
)

// Handler интерфейс обработчика HTTP-прокси запросов.
type Handler interface {
	http.Handler
	lifecycle.Closable

	// Done возвращает канал который открыт до тех пор пока обработчик активен.
	Done() <-chan error
}
