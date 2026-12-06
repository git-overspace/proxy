package selective

import (
	"time"

	"git.overspace/proxy"
)

type componentCfg struct {
	dialTimeout      time.Duration
	idleConnTimeout  time.Duration
	keepAliveTimeout time.Duration
	rules            map[string]string
}

func normalizeCfg(c proxy.SelectiveConfig) (*componentCfg, error) {
	cfg := componentCfg{
		dialTimeout:      max(c.DialTimeout, 2*time.Second),
		idleConnTimeout:  max(c.IdleConnTimeout, 70*time.Second),
		keepAliveTimeout: max(c.KeepAliveTimeout, 15*time.Second),
		rules:            c.Rules,
	}
	return &cfg, cfg.validate()
}
func (c *componentCfg) validate() error {
	return nil
}
