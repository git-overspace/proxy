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

// TimeoutConfig задаёт таймауты обработчики HTTP-proxy запросов.
type TimeoutConfig struct {
	// DialTimeout задаёт время ожидания установления прокси соединения.
	DialTimeout time.Duration `mapstructure:",omitempty" comment:"Maximum time to establish an outbound connection."`
	// IdleConnTimeout задаёт время простоя прокси соединения после которого оно будет закрыто.
	IdleConnTimeout time.Duration `mapstructure:",omitempty" comment:"Maximum idle time before a CONNECT tunnel is closed."`
	// KeepAliveTimeout задает интервал между проверочными запросами (keep-alive probes) для активного сетевого соединения.
	KeepAliveTimeout time.Duration `mapstructure:",omitempty" comment:"Interval between TCP keep-alive probes when forwarding HTTP requests."`
}

// Config конфигурация простого обработчика HTTP-proxy запросов.
type Config struct {
	// TimeoutConfig задаёт таймауты обработчики HTTP-proxy запросов.
	TimeoutConfig
	// ProxyURL задает адрес вышестоящего прокси сервера, который будет использован, если задан.
	ProxyURL *url.URL `mapstructure:",omitempty" comment:"Optional upstream proxy URL. If omitted, connections are made directly."`
}

type proxyConfig interface {
	ProxyConfig() *Config
}

// ProxyConfig возвращает конфигурацию простого обработчика HTTP-proxy запросов..
func (c *Config) ProxyConfig() *Config {
	return c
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
