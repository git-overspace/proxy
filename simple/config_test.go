package simple

import (
	"net/url"
	"testing"
	"time"

	"git.overspace/proxy"
)

func TestConfigDefaults(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second, time.Millisecond} {
		t.Run(timeout.String(), func(t *testing.T) {
			input := proxy.SimpleConfig{TimeoutConfig: proxy.TimeoutConfig{DialTimeout: timeout, IdleConnTimeout: timeout, KeepAliveTimeout: timeout}}
			got, err := normalizeCfg(input)
			if err != nil {
				t.Fatal(err)
			}
			if got.dialTimeout != 2*time.Second || got.idleConnTimeout != 70*time.Second || got.keepAliveTimeout != 15*time.Second {
				t.Fatalf("default config = %+v", got)
			}
		})
	}
}

func TestConfigCustomValues(t *testing.T) {
	upstream := &url.URL{Host: "PROXY.TEST:3128", User: url.UserPassword("user", "password"), Path: "/ignored"}
	input := proxy.SimpleConfig{
		TimeoutConfig: proxy.TimeoutConfig{DialTimeout: 3 * time.Second, IdleConnTimeout: 90 * time.Second, KeepAliveTimeout: 30 * time.Second},
		ProxyURL:      upstream,
	}
	before := input
	got, err := normalizeCfg(input)
	if err != nil {
		t.Fatal(err)
	}
	if got.dialTimeout != input.DialTimeout || got.idleConnTimeout != input.IdleConnTimeout || got.keepAliveTimeout != input.KeepAliveTimeout {
		t.Fatalf("custom config = %+v", got)
	}
	if got.proxyURL.String() != "http://user:password@proxy.test:3128" {
		t.Fatalf("normalized proxy URL = %s", got.proxyURL)
	}
	if input != before || upstream.Scheme != "" || upstream.Host != "PROXY.TEST:3128" || upstream.Path != "/ignored" {
		t.Fatal("configuration preparation changed source values")
	}
}

func TestProxyRejectsInvalidConfig(t *testing.T) {
	for _, upstream := range []*url.URL{
		{Scheme: "https", Host: "proxy.test:3128"},
		{Scheme: "socks5", Host: "proxy.test:1080"},
		{Scheme: "http", Host: "proxy.test"},
		{Scheme: "http", Host: "proxy.test:65536"},
	} {
		t.Run(upstream.String(), func(t *testing.T) {
			got, err := Proxy(testConfig{ProxyURL: upstream}, nil)
			if err == nil || got != nil {
				t.Fatalf("Proxy() = %v, %v; want configuration error", got, err)
			}
		})
	}
}
