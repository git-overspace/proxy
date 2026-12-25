package config

import (
	"time"

	"git.overspace/proxy/selective"
	"git.overspace/proxy/simple"
)

// Config содержит конфигурацию приложения OverProxy.
type Config struct {
	// Address задаёт адрес для приёма локальных HTTP-прокси-запросов.
	Address string `mapstructure:",omitempty" comment:"Address on which the HTTP proxy will listen for connections."`
	// ShutdownTimeout задаёт верхнюю границу ожидания при остановке.
	ShutdownTimeout time.Duration `mapstructure:",omitempty" comment:"Graceful application shutdown timeout."`
	// Proxy задаёт конфигурацию встроенного HTTP-прокси сервера.
	Proxy selective.Config `mapstructure:",omitempty" comment:"Configuration of the selective HTTP proxy."`
}

// Proxy возвращает конфигурацию встроенного HTTP-прокси сервера.
func (c *Config) ProxyConfig() *selective.Config {
	return &c.Proxy
}

// DefaultConfig возвращает начальную конфигурацию OverProxy.
func DefaultConfig() Config {
	return Config{
		Address:         "[::1]:8080",
		ShutdownTimeout: 3 * time.Second,
		Proxy: selective.Config{
			TimeoutConfig: simple.TimeoutConfig{
				DialTimeout:      2 * time.Second,
				IdleConnTimeout:  70 * time.Second,
				KeepAliveTimeout: 15 * time.Second,
			},
			Rules: map[string]string{
				"*": "DIRECT",
			},
		},
	}
}
