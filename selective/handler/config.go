package handler

import (
	"time"

	"git.overspace/proxy/selective/config"
)

type timeoutConfig struct {
	dialTimeout      time.Duration
	idleConnTimeout  time.Duration
	keepAliveTimeout time.Duration
}

func normalizeTimeoutConfig(c config.SelectiveConfig) (timeoutConfig, error) {
	return timeoutConfig{
		dialTimeout:      max(c.DialTimeout, 2*time.Second),
		idleConnTimeout:  max(c.IdleConnTimeout, 70*time.Second),
		keepAliveTimeout: max(c.KeepAliveTimeout, 15*time.Second),
	}, nil
}
