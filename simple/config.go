package simple

import (
	"errors"
	"net/url"
	"time"

	"git.overspace/proxy"
	"git.overspace/proxy/internal/utils"
)

type componentCfg struct {
	dialTimeout      time.Duration
	idleConnTimeout  time.Duration
	keepAliveTimeout time.Duration
	proxyURL         *url.URL
}

func normalizeCfg(c proxy.SimpleConfig) (*componentCfg, error) {
	cfg := componentCfg{
		dialTimeout:      max(c.DialTimeout, 2*time.Second),
		idleConnTimeout:  max(c.IdleConnTimeout, 70*time.Second),
		keepAliveTimeout: max(c.KeepAliveTimeout, 15*time.Second),
		proxyURL:         c.ProxyURL,
	}
	return &cfg, cfg.validate()
}
func (c *componentCfg) validate() error {
	var err error
	if c.proxyURL != nil {
		c.proxyURL, err = utils.ValidateProxyURL(c.proxyURL.String())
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
