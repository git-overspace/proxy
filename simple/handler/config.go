package handler

import (
	"net/url"
	"time"

	c "git.overspace/proxy/simple/config"
	"git.overspace/proxy/simple/utils"
)

type config_ struct {
	dialTimeout      time.Duration
	idleConnTimeout  time.Duration
	keepAliveTimeout time.Duration
	proxyURL         *url.URL
}

func handlerConfig(c c.SimpleConfig) (config_, error) {
	cfg := config_{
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
