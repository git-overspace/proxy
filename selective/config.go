package selective

import (
	"time"

	"git.overspace/proxy/simple"
)

const (
	minDialTimeout      = 2 * time.Second
	minIdleConnTimeout  = 70 * time.Second
	minKeepAliveTimeout = 15 * time.Second
)

// Config задаёт конфигурацию селективного обработчика HTTP-proxy запросов.
type Config struct {
	// TimeoutConfig задаёт таймауты обработчики HTTP-proxy запросов.
	simple.TimeoutConfig
	// Rules сопоставляет доменные суффиксы и CIDR-подсети с правилами обработки прокси запросов.
	Rules map[string]string `comment:"Proxy routing rules keyed by domain suffix or CIDR subnet.\n Use '*' for the default rule."`
}

type proxyConfig interface {
	ProxyConfig() *Config
}

// ProxyConfig возвращает конфигурацию селективного обработчика HTTP-proxy запросов.
func (c *Config) ProxyConfig() *Config {
	return c
}

type newConfig struct {
	dialTimeout      time.Duration
	idleConnTimeout  time.Duration
	keepAliveTimeout time.Duration
	rules            map[string]string
}

func (c *Config) newConfig() (newConfig, error) {
	defaultRules := make(map[string]string)
	if c.Rules != nil {
		defaultRules = c.Rules
	}
	cfg := newConfig{
		dialTimeout:      max(c.DialTimeout, minDialTimeout),
		idleConnTimeout:  max(c.IdleConnTimeout, minIdleConnTimeout),
		keepAliveTimeout: max(c.KeepAliveTimeout, minKeepAliveTimeout),
		rules:            defaultRules,
	}
	return cfg, nil
}
