package handler

import (
	"context"
	"net/http"
)

type lifecycleHandler struct {
	serve    http.HandlerFunc
	close    func() error
	shutdown func(context.Context) error
}

func (h lifecycleHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.serve(w, r) }

func (h lifecycleHandler) Close() error {
	if h.close == nil {
		return nil
	}
	return h.close()
}

func (h lifecycleHandler) Shutdown(ctx context.Context) error { return h.shutdown(ctx) }
