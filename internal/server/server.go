package server

import (
	"fmt"
	"net"

	"git.overspace/proxy/selective"
	"git.overspace/server"
	"git.overspace/utils/log"
)

// New запускает встроенный прокси и создаёт HTTP-сервер приложения.
func New(cfg any, logger log.Logger) (server.Server, error) {
	// Создание и запуск прокси сервиса
	proxyHandler, err := selective.New(selective.DefaultSelector, cfg, logger)
	if err != nil {
		return nil, fmt.Errorf("proxy: %w", err)
	}
	srv, err := server.New(proxyHandler, logger, server.WithOnListening(func(addr net.Addr) {
		logger.Printf("Establishing listening on %s", addr.String())
	}),
	)
	if err != nil {
		_ = proxyHandler.Abort()
		return nil, err
	}
	return srv, nil
}
