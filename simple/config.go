package simple

import (
	"net/url"
	"time"

	"git.overspace/proxy/utils"
)

const (
	minDialTimeout      = 2 * time.Second
	minIdleConnTimeout  = 70 * time.Second
	minKeepAliveTimeout = 15 * time.Second
)

// Config конфигурация простого обработчика HTTP-proxy запросов.
type Config struct {
	// DialTimeout задаёт время ожидания установления прокси соединения.
	DialTimeout time.Duration
	// IdleConnTimeout задаёт время простоя прокси соединения после которого оно будет закрыто.
	IdleConnTimeout time.Duration
	// KeepAliveTimeout задает интервал между проверочными запросами (keep-alive probes) для активного сетевого соединения.
	KeepAliveTimeout time.Duration
	// ProxyURL задает адрес вышестоящего прокси сервера, который будет использован, если задан.
	ProxyURL *url.URL
}

type newConfig struct {
	dialTimeout      time.Duration
	idleConnTimeout  time.Duration
	keepAliveTimeout time.Duration
	proxyURL         *url.URL
}

func (c *Config) newConfig() (newConfig, error) {
	cfg := newConfig{
		dialTimeout:      max(c.DialTimeout, minDialTimeout),
		idleConnTimeout:  max(c.IdleConnTimeout, minIdleConnTimeout),
		keepAliveTimeout: max(c.KeepAliveTimeout, minKeepAliveTimeout),
		proxyURL:         c.ProxyURL,
	}
	return cfg, cfg.validate()
}
func (c *newConfig) validate() error {
	var err error
	if c.proxyURL != nil {
		c.proxyURL, err = utils.ValidateProxyURL(c.proxyURL.String())
	}
	return err
}

type hasConfig interface {
	ProxyConfig() *Config
}

// ProxyConfig возвращает конфигурацию обработчика для [New].
func (c *Config) ProxyConfig() *Config {
	return c
}
