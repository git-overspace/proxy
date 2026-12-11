package handler

import (
	"net/url"
	"testing"
	"time"

	"git.overspace/proxy/handlers"
)

func TestConfigDefaults(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second, time.Millisecond} {
		t.Run(timeout.String(), func(t *testing.T) {
			input := handlers.Config{
				TimeoutConfig: handlers.TimeoutConfig{
					DialTimeout:      timeout,
					IdleConnTimeout:  timeout,
					KeepAliveTimeout: timeout,
				},
			}
			got, err := normalizeHandlerConfig(input)
			if err != nil {
				t.Fatal(err)
			}
			want := handlerConfig{
				dialTimeout:      2 * time.Second,
				idleConnTimeout:  70 * time.Second,
				keepAliveTimeout: 15 * time.Second,
			}
			if got != want {
				t.Fatalf("default config = %+v, want %+v", got, want)
			}
		})
	}
}

func TestConfigCustomValues(t *testing.T) {
	upstream := &url.URL{
		Host:     "PROXY.TEST:3128",
		User:     url.UserPassword("user", "password"),
		Path:     "/ignored",
		RawQuery: "key=value",
		Fragment: "ignored",
	}
	before := *upstream
	input := handlers.Config{
		TimeoutConfig: handlers.TimeoutConfig{
			DialTimeout:      3 * time.Second,
			IdleConnTimeout:  90 * time.Second,
			KeepAliveTimeout: 30 * time.Second,
		},
		ProxyURL: upstream,
	}
	got, err := normalizeHandlerConfig(input)
	if err != nil {
		t.Fatal(err)
	}
	if got.dialTimeout != input.DialTimeout || got.idleConnTimeout != input.IdleConnTimeout || got.keepAliveTimeout != input.KeepAliveTimeout {
		t.Fatalf("custom config = %+v, want timeouts %+v", got, input.TimeoutConfig)
	}
	const wantURL = "http://user:password@proxy.test:3128"
	if got.proxyURL == nil || got.proxyURL.String() != wantURL {
		t.Fatalf("normalized proxy URL = %v, want %s", got.proxyURL, wantURL)
	}
	if *upstream != before {
		t.Fatal("configuration preparation changed the source proxy URL")
	}
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	for _, upstream := range []*url.URL{
		{Scheme: "socks4", Host: "proxy.test:1080"},
		{Scheme: "http", Host: "proxy.test"},
		{Scheme: "http", Host: "proxy.test:65536"},
	} {
		t.Run(upstream.String(), func(t *testing.T) {
			got, err := New(handlers.Config{ProxyURL: upstream}, nil)
			if err == nil || got != nil {
				t.Fatalf("New() = %v, %v; want configuration error", got, err)
			}
		})
	}
}
