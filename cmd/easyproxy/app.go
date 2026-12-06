package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"git.overspace/proxy"
	"git.overspace/proxy/simple"
	"git.overspace/utils/log"
)

// run запускает сервер и останавливает его при отмене ctx или ошибке обслуживания.
func run(ctx context.Context, cfg *Config, log log.Logger) (runErr error) {
	// Создание сервера.
	srv, err := proxy.New(simple.Proxy, cfg, log)
	if err != nil {
		return fmt.Errorf("create: %w", err)
	}
	defer func() {
		runErr = errors.Join(runErr, srv.Close())
	}()

	// Запуск сервера.
	listener, err := net.Listen("tcp", cfg.Address)
	if err != nil {
		return fmt.Errorf("listen: %v", err)
	}
	log.Printf("Starting listen on %s", listener.Addr())
	srvDone := srv.AsyncServe(listener)

	// Ожидание завершения контекста или ошибки основного компонента
	select {
	case err := <-srvDone:
		if err != nil {
			return fmt.Errorf("serve: %w", err)
		}
	case <-ctx.Done():
		log.Print("Shutting down ...")
		ctx, cancel := context.WithTimeout(context.Background(), max(cfg.ShutdownTimeout, time.Millisecond*500))
		defer cancel()
		return srv.Shutdown(ctx)
	}
	return nil
}
