package proxy

import (
	"net/http"
	"time"
)

type opts struct {
	httpServer *http.Server
}

// Option определяет опцию функции конструктора [New].
type Option func(*opts)

// applyOptions загружает и возвращает опции
func applyOptions(options ...Option) opts {
	var o opts
	for _, option := range options {
		option(&o)
	}
	return o
}

// WithServer базовый http.Server.
func WithServer(httpServer *http.Server) Option {
	return func(o *opts) {
		o.httpServer = httpServer
	}
}

func defaultHttpServer() *http.Server {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	return &http.Server{
		ReadHeaderTimeout: 500 * time.Millisecond,
		Protocols:         protocols,
	}
}
