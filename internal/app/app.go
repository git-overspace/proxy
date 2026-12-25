package app

import (
	"context"
	"fmt"
	"net"

	"git.overspace/proxy/internal/server"
	"git.overspace/utils/log"
)

// Run запускает приложения и останавливает его в случае отмены контекста или ошибки.
func Run(ctx context.Context, cfg *Config, logger log.Logger) error {
	appCfg, err := runConfig(cfg)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	// Создание и запуск сервера
	nodeServer, err := server.New(cfg, logger)
	if err != nil {
		return fmt.Errorf("server: %w", err)
	}
	listener, err := net.Listen("tcp", appCfg.address)
	if err != nil {
		defer nodeServer.Abort()
		return fmt.Errorf("listener: %w", err)
	}
	serveCh := nodeServer.AsyncServe(listener)

	// Ожидание завершения контекста или ошибки приложения.
	select {
	case err := <-serveCh:
		_ = nodeServer.Abort()
		if err != nil {
			return fmt.Errorf("serve: %w", err)
		}
	case <-ctx.Done():
		logger.Println("Shutting down ...")
		ctx, cancel := context.WithTimeout(context.Background(), appCfg.shutdownTimeout)
		defer cancel()
		return nodeServer.Shutdown(ctx)
	}
	return nil
}
