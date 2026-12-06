package proxy_test

import (
	"net/url"

	"git.overspace/proxy"
)

type upstreamConfig struct{ url *url.URL }

func (c upstreamConfig) SimpleConfig() proxy.SimpleConfig {
	return proxy.SimpleConfig{ProxyURL: c.url}
}

func (c upstreamConfig) SelectiveConfig() proxy.SelectiveConfig {
	return proxy.SelectiveConfig{Rules: map[string]string{"*": "PROXY=" + c.url.String()}}
}
