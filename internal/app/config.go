package app

import (
	"cmp"
	"fmt"
	"net"
	"time"

	"git.overspace/proxy/internal/config"
)

// Config задаёт конфигурацию запуска приложения.
type Config = config.Config

const (
	minShutdownTimeout     = 500 * time.Millisecond
	defaultShutdownTimeout = 3 * time.Second
)

type config_ struct {
	address         string
	shutdownTimeout time.Duration
}

func runConfig(c *Config) (config_, error) {
	validate := func() error {
		if c.Address == "" {
			return fmt.Errorf("required address value")
		}
		if _, err := net.ResolveTCPAddr("tcp", c.Address); err != nil {
			return fmt.Errorf("wrong address: %w", err)
		}
		return nil
	}
	return config_{
		address: c.Address,
		shutdownTimeout: max(
			cmp.Or(c.ShutdownTimeout, defaultShutdownTimeout),
			minShutdownTimeout,
		),
	}, validate()
}
