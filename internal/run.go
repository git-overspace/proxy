package internal

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"git.overspace/utils/log"
)

type runConfig struct {
	listenAddress   string
	shutdownTimeout time.Duration
}

// Run обслуживает HTTP-запросы до отмены контекста или ошибки сервера.
func Run(ctx context.Context, cf configFactory, log log.Logger) error {
	// Получение проверенной и нормализованной конфигурации.
	cfg, err := cf.runConfig()
	if err != nil {
		return fmt.Errorf("config: %v", err)
	}

	// Создание и настройка основного компонента приложения приложения
	srv := http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, http.StatusText(http.StatusNotImplemented), http.StatusNotImplemented)
		}),
	}

	srvDone := make(chan error, 16)
	// Запуск прослушивания на адресе в отдельной гороутине.
	go func() {
		listener, err := net.Listen("tcp", cfg.listenAddress)
		if err != nil {
			srvDone <- fmt.Errorf("ingress: %w", err)
			return
		} else {
			defer listener.Close()
		}

		log.Printf("Establishing listening on %s", listener.Addr().String())
		if err := srv.Serve(listener); err != nil &&
			!errors.Is(err, http.ErrServerClosed) {
			srvDone <- fmt.Errorf("ingress: %w", err)
		}
	}()

	// Ожидание завершения контекста или ошибки основного компонента
	select {
	case err := <-srvDone:
		if err != nil {
			return err
		}
	case <-ctx.Done():
		log.Print("Shutting down ...")
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.shutdownTimeout)
		defer shutdownCancel()
		return srv.Shutdown(shutdownCtx)
	}
	return nil
}
