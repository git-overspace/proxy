package internal

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"git.overspace/proxy"
	"git.overspace/utils/log"
)

type runConfig struct {
	listenAddress   string
	shutdownTimeout time.Duration
}

// Run обслуживает HTTP-запросы до отмены контекста или ошибки сервера.
func Run(ctx context.Context, cf configFactory, log log.Logger) (runErr error) {
	// Получение проверенной и нормализованной конфигурации.
	cfg, err := cf.runConfig()
	if err != nil {
		return fmt.Errorf("config: %v", err)
	}

	// Создание и связывание основных компонентов приложения.
	proxyHandler, err := proxy.New(cf.proxyConfig(), log)
	if err != nil {
		return fmt.Errorf("proxy: %v", err)
	}
	srv := proxy.Server{
		Handler: proxyHandler,
	}
	listener, err := net.Listen("tcp", cfg.listenAddress)
	if err != nil {
		return fmt.Errorf("listen: %v", err)
	}
	defer func() {
		runErr = errors.Join(runErr, srv.Close())
	}()

	// Запуск сервера.
	log.Printf("Establishing listening on %s", listener.Addr().String())
	srvDone := srv.AsyncServe(listener)

	// Ожидание завершения контекста или ошибки основного компонента
	select {
	case err := <-srvDone:
		if err != nil {
			return fmt.Errorf("serve: %w", err)
		}
	case <-ctx.Done():
		log.Print("Shutting down ...")
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.shutdownTimeout)
		defer shutdownCancel()
		return srv.Shutdown(shutdownCtx)
	}
	return nil
}
