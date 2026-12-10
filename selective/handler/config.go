package handler

import (
	"time"

	"git.overspace/proxy/selective/config"
)

type config_ struct {
	dialTimeout      time.Duration
	idleConnTimeout  time.Duration
	keepAliveTimeout time.Duration
	rules            map[string]string
}

func handlerConfig(c config.SelectiveConfig) (config_, error) {
	cfg := config_{
		dialTimeout:      max(c.DialTimeout, 2*time.Second),
		idleConnTimeout:  max(c.IdleConnTimeout, 70*time.Second),
		keepAliveTimeout: max(c.KeepAliveTimeout, 15*time.Second),
		rules:            c.Rules,
	}
	return cfg, nil
}
