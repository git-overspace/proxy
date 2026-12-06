package proxy

import (
	"net/http"

	"git.overspace/utils/lifecycle"
	"git.overspace/utils/log"
)

// Handler обрабатывает HTTP-прокси запросы.
type Handler interface {
	http.Handler
	lifecycle.Closable
}

// Option определяет опцию функции конструктора [New].
type Option func(any)

// Factory обработчиков HTTP-proxy запросов.
type Factory func(cf ConfigFactory, log log.Logger, options ...Option) (Handler, error)
