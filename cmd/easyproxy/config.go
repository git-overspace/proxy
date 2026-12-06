package main

import (
	"net/url"
	"time"

	"git.overspace/proxy"
)

// Config задаёт адрес прослушивания, вышестоящий прокси и время на остановку.
type Config struct {
	// Address задаёт TCP-адрес, на котором сервер принимает запросы.
	Address string
	// ProxyURL задаёт вышестоящий HTTP-прокси; nil означает прямое подключение.
	ProxyURL *url.URL
	// ShutdownTimeout задаёт верхнюю границу ожидания при остановке.
	ShutdownTimeout time.Duration
}

func (c *Config) SelectiveConfig() proxy.SelectiveConfig { return proxy.SelectiveConfig{} }

// SimpleConfig возвращает конфигурацию простого обработчика HTTP-proxy запросов.
func (c *Config) SimpleConfig() proxy.SimpleConfig {
	return proxy.SimpleConfig{
		ProxyURL: c.ProxyURL,
	}
}

// loadConfig загружает конфигурацию приложения.
func loadConfig() (*Config, error) {
	cfg := Config{
		Address:  "[::1]:8080",
		ProxyURL: nil,
	}
	return &cfg, applyFlags(&cfg)
}
