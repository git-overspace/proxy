package proxy

import (
	"errors"
	"net/url"
	"time"
)

// Config задаёт параметры компонента HTTP-прокси.
type Config struct {
	// DialTimeout задаёт время ожидания установления прокси соединения.
	DialTimeout time.Duration
	// IdleTimeout задаёт время простоя прокси соединения после которого оно будет закрыто.
	IdleTimeout time.Duration
	// KeepAliveTimeout задает интервал между проверочными запросами (keep-alive probes) для активного сетевого соединения.
	KeepAliveTimeout time.Duration
	// ProxyURL задает адрес вышестоящего internet прокси сервера используемого если задан, по умалчиванию.
	ProxyURL *url.URL
}

type configFactory interface {
	newConfig() (*newConfig, error)
}

func (c *Config) newConfig() (*newConfig, error) {
	cfg := newConfig{
		dialTimeout:      max(c.DialTimeout, 2*time.Second),
		idleTimeout:      max(c.IdleTimeout, 70*time.Second),
		keepAliveTimeout: max(c.KeepAliveTimeout, 15*time.Second),
		proxyURL:         c.ProxyURL,
	}
	return &cfg, cfg.validate()
}
func (c *newConfig) validate() error {
	var err error
	if c.proxyURL != nil {
		c.proxyURL, err = ValidateProxyURL(c.proxyURL.String())
		if err != nil {
			return err
		}
		if c.proxyURL.Scheme != "" {
			if c.proxyURL.Scheme != "http" {
				return errors.New("only http scheme support")
			}
		} else {
			c.proxyURL.Scheme = "http"
		}
	}
	return nil
}
