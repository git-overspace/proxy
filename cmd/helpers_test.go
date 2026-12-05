package main

import (
	"flag"
	"net/url"
	"os"
	"testing"
	"time"
)

func configureFlags(t *testing.T, args ...string) {
	t.Helper()
	oldFlags, oldUsage, oldArgs := flag.CommandLine, flag.Usage, os.Args
	oldAddress, oldProxy, oldConfig, oldSave := flagAddress, flagProxy, flagConfig, flagConfigSave
	t.Cleanup(func() {
		flag.CommandLine, flag.Usage, os.Args = oldFlags, oldUsage, oldArgs
		flagAddress, flagProxy, flagConfig, flagConfigSave = oldAddress, oldProxy, oldConfig, oldSave
	})
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("http_proxy", "")
	flag.CommandLine = flag.NewFlagSet("overproxy", flag.ExitOnError)
	os.Args = append([]string{"overproxy"}, args...)
	initFlags()
}

type EmbeddedConfig struct {
	Upstream    *url.URL
	DialTimeout time.Duration `comment:"Connection timeout."`
}

type testConfig struct {
	HTTPAddress     string        `mapstructure:"listen" comment:"Listen address."`
	ShutdownTimeout time.Duration `comment:"Shutdown timeout."`
	Section         struct {
		EmbeddedConfig
		AllowTLD []string
	} `comment:"Proxy settings."`
	Ignored  string `mapstructure:"-"`
	Optional string `mapstructure:",omitempty"`
}
