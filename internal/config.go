package internal

import (
	"cmp"
	"fmt"
	"net"
	"time"
)

// Config публичная конфигурация приложения
type Config struct {
	// ListenAddress задаёт адрес прослушивания HTTP-proxy подключений.
	ListenAddress string `comment:"HTTP-proxy listen address."`
	// ShutdownTimeout задаёт планируемое время ожидания плавной остановки
	ShutdownTimeout time.Duration `comment:"Graceful shutdown timeout."`
}

type configFactory interface {
	runConfig() (runConfig, error)
}

// runConfig возвращает нормализованную и проверенную конфигурации запуска приложения.
func (c *Config) runConfig() (runConfig, error) {
	cfg := runConfig{
		listenAddress:   cmp.Or(c.ListenAddress, "[::1]:5080"),
		shutdownTimeout: max(c.ShutdownTimeout, time.Millisecond*500),
	}
	return cfg, cfg.validate()
}
func (c *runConfig) validate() error {
	if _, err := net.ResolveTCPAddr("tcp", c.listenAddress); err != nil {
		return fmt.Errorf("wrong listen address: %w", err)
	}
	return nil
}
