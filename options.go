package proxy

import (
	"net/http"
	"time"
)

// Options хранит настройки HTTP-сервера, применяемые при создании [Proxy].
type Options struct {
	httpServer *http.Server
}

// Option определяет опцию функции конструктора [New].
type Option func(*Options)

// applyOptions загружает и возвращает опции
func applyOptions(options ...Option) Options {
	var o Options
	for _, option := range options {
		option(&o)
	}
	return o
}

// WithServer базовый http.Server.
func WithServer(httpServer *http.Server) Option {
	return func(o *Options) {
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
