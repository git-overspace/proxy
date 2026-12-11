package handler

import (
	"net/url"
	"time"

	"git.overspace/proxy/handlers/config"
	"git.overspace/proxy/simple/utils"
)

type handlerConfig struct {
	dialTimeout      time.Duration
	idleConnTimeout  time.Duration
	keepAliveTimeout time.Duration
	proxyURL         *url.URL
}

func normalizeHandlerConfig(c config.HandlerConfig) (handlerConfig, error) {
	cfg := handlerConfig{
		dialTimeout:      max(c.DialTimeout, 2*time.Second),
		idleConnTimeout:  max(c.IdleConnTimeout, 70*time.Second),
		keepAliveTimeout: max(c.KeepAliveTimeout, 15*time.Second),
		proxyURL:         c.ProxyURL,
	}
	var err error
	if cfg.proxyURL != nil {
		cfg.proxyURL, err = utils.ValidateProxyURL(cfg.proxyURL.String())
	}
	return cfg, err
}
