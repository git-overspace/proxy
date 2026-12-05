package main

import (
	"bytes"
	"flag"
	"net/url"
	"os"
	"strings"
	"testing"

	app "git.overspace/proxy/internal"
)

func TestApplyFlagsPriority(t *testing.T) {
	for _, tt := range []struct {
		name                     string
		args                     []string
		address, proxy, envProxy string
		wantAddress, wantProxy   string
		wantError                string
	}{
		{name: "defaults", wantAddress: "[::1]:8080"},
		{name: "preserve config", address: "127.0.0.1:9000", proxy: "http://config.test:3128", envProxy: "http://env.test:3128", wantAddress: "127.0.0.1:9000", wantProxy: "http://config.test:3128"},
		{name: "explicit default address", args: []string{"-addr", "[::1]:8080"}, address: "127.0.0.1:9000", wantAddress: "[::1]:8080"},
		{name: "explicit overrides", args: []string{"-addr", "127.0.0.1:7000", "-proxy", "cli.test:8080"}, proxy: "http://config.test:3128", wantAddress: "127.0.0.1:7000", wantProxy: "//cli.test:8080"},
		{name: "disable proxy", args: []string{"-proxy="}, proxy: "http://config.test:3128", envProxy: "http://env.test:3128", wantAddress: "[::1]:8080"},
		{name: "environment fallback", envProxy: "http://env.test:3128", wantAddress: "[::1]:8080", wantProxy: "http://env.test:3128"},
		{name: "empty address ignored", args: []string{"-addr="}, address: "127.0.0.1:9000", wantAddress: "127.0.0.1:9000"},
		{name: "invalid address", args: []string{"-addr", "127.0.0.1:65536"}, wantError: "-addr"},
		{name: "invalid proxy", args: []string{"-proxy", "http://missing-port.test"}, wantError: "-proxy"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			configureFlags(t, tt.args...)
			if tt.envProxy != "" {
				t.Setenv("HTTP_PROXY", tt.envProxy)
				if !strings.Contains(strings.Join(tt.args, " "), "-proxy") {
					flagProxy = systemProxy(false)
				}
			}
			cfg := app.Config{ListenAddress: tt.address}
			if tt.proxy != "" {
				var err error
				cfg.ProxyURL, err = url.Parse(tt.proxy)
				if err != nil {
					t.Fatal(err)
				}
			}
			err := applyFlags(&cfg)
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("applyFlags() = %v; want %s error", err, tt.wantError)
				}
				return
			}
			gotProxy := ""
			if cfg.ProxyURL != nil {
				gotProxy = cfg.ProxyURL.String()
			}
			if err != nil || cfg.ListenAddress != tt.wantAddress || gotProxy != tt.wantProxy {
				t.Fatalf("applyFlags() = %+v, %v; want address %q, proxy %q", cfg, err, tt.wantAddress, tt.wantProxy)
			}
		})
	}
}

func TestSystemProxy(t *testing.T) {
	for _, tt := range []struct{ name, upper, lower, want, redacted string }{
		{name: "unset"},
		{name: "upper priority", upper: "HTTP://User:secret@PROXY.TEST:3128/path", lower: "http://other.test:8080", want: "http://User:secret@proxy.test:3128", redacted: "http://User:xxxxx@proxy.test:3128"},
		{name: "lower fallback", lower: "proxy.test:3128", want: "http://proxy.test:3128", redacted: "http://proxy.test:3128"},
		{name: "invalid upper ignored", upper: "invalid", lower: "http://other.test:8080"},
		{name: "unsupported scheme", upper: "https://proxy.test:3128"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HTTP_PROXY", tt.upper)
			t.Setenv("http_proxy", tt.lower)
			if got := systemProxy(false); got != tt.want {
				t.Errorf("systemProxy(false) = %q; want %q", got, tt.want)
			}
			if got := systemProxy(true); got != tt.redacted {
				t.Errorf("systemProxy(true) = %q; want %q", got, tt.redacted)
			}
		})
	}
}

func TestInitFlagsAndUsage(t *testing.T) {
	configureFlags(t, "-conf", "settings.toml", "-conf-save")
	if flagConfig != "settings.toml" || !flagConfigSave {
		t.Fatalf("flags = %q, %t", flagConfig, flagConfigSave)
	}
	os.Args = []string{"/tmp/cmd"}
	flag.CommandLine = flag.NewFlagSet("cmd", flag.ExitOnError)
	if appName := initFlags(); appName != "overproxy" {
		t.Fatalf("initFlags() = %q", appName)
	}
	var output bytes.Buffer
	flag.CommandLine.SetOutput(&output)
	flagsUsage("overproxy")()
	for _, want := range []string{"Usage:", "overproxy FLAGS", "-addr", "-conf-save", "-proxy"} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("usage missing %q: %s", want, output.String())
		}
	}
}
