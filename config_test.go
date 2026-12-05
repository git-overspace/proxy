package proxy

import (
	"maps"
	"net/url"
	"reflect"
	"testing"
	"time"
)

func TestConfigDefaults(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second, time.Millisecond} {
		t.Run(timeout.String(), func(t *testing.T) {
			input := Config{DialTimeout: timeout, IdleTimeout: timeout, KeepAliveTimeout: timeout}
			got, err := input.newConfig()
			if err != nil {
				t.Fatal(err)
			}
			if got.dialTimeout != 2*time.Second || got.idleTimeout != 70*time.Second || got.keepAliveTimeout != 15*time.Second {
				t.Fatalf("default config = %+v", got)
			}
		})
	}
}

func TestConfigCustomValues(t *testing.T) {
	upstream := &url.URL{Host: "PROXY.TEST:3128", User: url.UserPassword("user", "password"), Path: "/ignored"}
	input := Config{DialTimeout: 3 * time.Second, IdleTimeout: 90 * time.Second, KeepAliveTimeout: 30 * time.Second, ProxyURL: upstream}
	before := input
	got, err := input.newConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got.dialTimeout != input.DialTimeout || got.idleTimeout != input.IdleTimeout || got.keepAliveTimeout != input.KeepAliveTimeout {
		t.Fatalf("custom config = %+v", got)
	}
	if got.proxyURL.String() != "http://user:password@proxy.test:3128" {
		t.Fatalf("normalized proxy URL = %s", got.proxyURL)
	}
	if !reflect.DeepEqual(input, before) || upstream.Scheme != "" || upstream.Host != "PROXY.TEST:3128" || upstream.Path != "/ignored" {
		t.Fatal("configuration preparation changed source values")
	}
}

func TestNewRejectsInvalidProxy(t *testing.T) {
	for _, upstream := range []*url.URL{
		{Scheme: "https", Host: "proxy.test:3128"},
		{Scheme: "socks5", Host: "proxy.test:1080"},
		{Scheme: "http", Host: "proxy.test"},
		{Scheme: "http", Host: "proxy.test:65536"},
	} {
		t.Run(upstream.String(), func(t *testing.T) {
			got, err := New(&Config{ProxyURL: upstream}, nil)
			if err == nil || got != nil {
				t.Fatalf("New() = %v, %v; want configuration error", got, err)
			}
		})
	}
}

func TestConfigRules(t *testing.T) {
	input := Config{
		ProxyURL: &url.URL{Host: "GLOBAL.TEST:3128"},
		Rules: map[string]string{
			"COM.": "PROXY", "XX.COM": "PROXY=HTTP://user:password@OVERRIDE.TEST:1080/ignored",
			"net": "DIRECT", "org": "DROP", "test": "HTTP/429",
		},
		DefaultRule: "HTTP/503",
	}
	before := input
	before.Rules = maps.Clone(input.Rules)
	got, err := input.newConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(input, before) || input.ProxyURL.Scheme != "" {
		t.Fatal("configuration preparation changed source values")
	}
	if got.rules["com"].proxyURL.String() != "http://global.test:3128" || got.rules["xx.com"].proxyURL.String() != "http://user:password@override.test:1080" {
		t.Fatal("rule proxy URLs were not normalized")
	}
	if got.rules["net"].kind != actionRoute || got.rules["net"].proxyURL != nil || got.rules["org"].kind != actionDrop || got.rules["test"].status != 429 || got.defaultAction.status != 503 {
		t.Fatal("rule actions were not prepared")
	}
	if key, ok := got.selector.Select("www.aa.xx.com"); !ok || key != "xx.com" {
		t.Fatalf("normalized rule selection = %q, %t", key, ok)
	}
}

func TestConfigRejectsInvalidRules(t *testing.T) {
	for _, value := range []string{
		"", "UNKNOWN", "HTTP/399", "HTTP/600", "HTTP/error", "PROXY=", "PROXY=http://proxy.test",
		"PROXY=socks5://proxy.test:1080", "PROXY=https://proxy.test:3128", "PROXY=http://proxy.test:65536",
	} {
		t.Run(value, func(t *testing.T) {
			h, err := New(&Config{Rules: map[string]string{"com": value}}, nil)
			if err == nil || h != nil {
				t.Fatalf("New() = %v, %v; want invalid action error", h, err)
			}
		})
	}
	for _, cfg := range []Config{
		{Rules: map[string]string{"com": "DIRECT"}, DefaultRule: "UNKNOWN"},
		{Rules: map[string]string{"COM.": "DIRECT", "com": "PROXY"}},
		{Rules: map[string]string{"": "DIRECT"}},
		{Rules: map[string]string{"192.0.2.0/33": "DIRECT"}},
		{Rules: map[string]string{"192.0.2.0/24": "DIRECT", "192.0.2.1/24": "PROXY"}},
	} {
		if h, err := New(&cfg, nil); err == nil || h != nil {
			t.Fatalf("New(%+v) = %v, %v; want configuration error", cfg, h, err)
		}
	}
}

func TestConfigWithoutRulesPreservesMode(t *testing.T) {
	for _, entries := range []map[string]string{nil, {}} {
		for _, upstream := range []*url.URL{nil, {Host: "proxy.test:3128"}} {
			cfg, err := (&Config{Rules: entries, DefaultRule: "invalid and ignored", Selector: &fixedSelector{key: "com"}, ProxyURL: upstream}).newConfig()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.selector != nil || cfg.defaultAction.kind != actionRoute || cfg.defaultAction.proxyURL != cfg.proxyURL {
				t.Fatal("empty rules changed the existing proxy mode")
			}
		}
	}
}
