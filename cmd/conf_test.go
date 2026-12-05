package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	app "git.overspace/proxy/internal"
	"git.overspace/utils/config"
)

func TestLoadConfigPrecedenceAndSave(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprintf("explicit=%t", explicit), func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("HOME", t.TempDir())
			const appName = "overproxy-review"
			filename := filepath.Join("."+appName, "config.toml")
			if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filename, []byte("listen_address = '127.0.0.1:9000'\nproxy_url = 'http://config.test:3128'\nshutdown_timeout = '2s'"), 0o600); err != nil {
				t.Fatal(err)
			}
			args := []string{"-conf-save", "-proxy="}
			wantAddress := "127.0.0.1:9000"
			if explicit {
				args = append(args, "-addr", "127.0.0.1:7000")
				wantAddress = "127.0.0.1:7000"
			}
			configureFlags(t, args...)
			var logs bytes.Buffer
			cfg, err := loadConfig(appName, log.New(&logs, "", 0))
			if err != nil {
				t.Fatal(err)
			}
			if cfg.ListenAddress != wantAddress || cfg.ProxyURL != nil || cfg.ShutdownTimeout != 2*time.Second {
				t.Fatalf("loaded config = %+v", cfg)
			}
			var saved app.Config
			path := filepath.Join(os.Getenv("HOME"), ".config", appName, "config.toml")
			if _, err := config.Load(&saved, appName, "config.toml", tomlFormat{}, path); err != nil || !reflect.DeepEqual(&saved, cfg) {
				t.Fatalf("saved config = %+v, %v; want %+v", saved, err, cfg)
			}
			for _, want := range []string{"Loaded configuration from:", "Configurations saved to file:"} {
				if !strings.Contains(logs.String(), want) {
					t.Errorf("log missing %q", want)
				}
			}
		})
	}
}

func TestLoadConfigDefaults(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	configureFlags(t)
	var logs bytes.Buffer
	cfg, err := loadConfig("overproxy-review-"+filepath.Base(t.TempDir()), log.New(&logs, "", 0))
	if err != nil || cfg == nil || cfg.ListenAddress != "[::1]:8080" || cfg.ProxyURL != nil {
		t.Fatalf("loadConfig() = %+v, %v", cfg, err)
	}
	if !strings.Contains(logs.String(), "Configuration file not found; used default") {
		t.Fatalf("log = %s", logs.String())
	}
}

func TestLoadConfigErrors(t *testing.T) {
	for _, state := range []string{"missing", "directory", "invalid syntax", "unknown field", "invalid flags", "save directory", "existing explicit save"} {
		t.Run(state, func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("HOME", t.TempDir())
			filename := filepath.Join(t.TempDir(), "config.toml")
			data := "listen_address = '127.0.0.1:9000'"
			args := []string{"-conf", filename}
			switch state {
			case "directory":
				filename = t.TempDir()
				args = []string{"-conf", filename}
			case "invalid syntax":
				data = "["
			case "unknown field":
				data = "unknown = true"
			case "invalid flags":
				args = append(args, "-addr", "127.0.0.1:65536")
			case "save directory":
				args = []string{"-conf-save"}
				if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".config"), []byte("not a directory"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "existing explicit save":
				args = append(args, "-conf-save")
			}
			if state != "missing" && state != "directory" && state != "save directory" {
				if err := os.WriteFile(filename, []byte(data), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			configureFlags(t, args...)
			cfg, err := loadConfig("overproxy-review", log.New(io.Discard, "", 0))
			if cfg != nil || err == nil {
				t.Fatalf("loadConfig() = %+v, %v; want error", cfg, err)
			}
			if state == "missing" && !strings.Contains(err.Error(), "not found") {
				t.Errorf("missing error = %v", err)
			}
			if state == "existing explicit save" {
				if !errors.Is(err, os.ErrExist) {
					t.Errorf("save error = %v; want ErrExist", err)
				}
				content, readErr := os.ReadFile(filename)
				if readErr != nil || string(content) != data {
					t.Fatalf("explicit file changed: %q, %v", content, readErr)
				}
			}
		})
	}
}

func TestTOMLFileRoundTrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	input := app.Config{
		ListenAddress:   "127.0.0.1:8080",
		ProxyURL:        &url.URL{Scheme: "http", Host: "proxy.example:3128"},
		Rules:           map[string]string{"com": "PROXY", "xx.com": "DIRECT", "192.0.2.0/24": "HTTP/451", "2001:db8::/32": "DROP"},
		DefaultRule:     "PROXY=http://override.example:1080",
		ShutdownTimeout: time.Second,
	}
	filename, err := config.Save(&input, "testapp", "config.toml", tomlFormat{})
	if err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(os.Getenv("HOME"), ".config", "testapp", "config.toml")
	if filename != wantPath {
		t.Fatalf("Save() path = %q; want %q", filename, wantPath)
	}
	var output app.Config
	loaded, err := config.Load(&output, "testapp", "config.toml", tomlFormat{}, filename)
	if err != nil || loaded != filename || !reflect.DeepEqual(output, input) {
		t.Fatalf("Load() = %q, %v; config = %+v; want %+v", loaded, err, output, input)
	}
}

func TestTOMLParseErrorPreservesConfiguration(t *testing.T) {
	cfg := testConfig{HTTPAddress: "original"}
	if err := config.Decode([]byte("listen = 'changed'\n["), &cfg, tomlFormat{}); err == nil {
		t.Fatal("Decode accepted invalid TOML")
	}
	if cfg.HTTPAddress != "original" {
		t.Fatalf("configuration changed after syntax error: %+v", cfg)
	}
}

func TestConfigRoundTrip(t *testing.T) {
	proxyURL, err := url.Parse("http://user:secret@proxy.example:8080/path?key=value#fragment")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name     string
		upstream *url.URL
	}{
		{name: "direct"},
		{name: "upstream", upstream: proxyURL},
	} {
		t.Run(test.name, func(t *testing.T) {
			original := testConfig{HTTPAddress: ":5080", ShutdownTimeout: 500 * time.Millisecond}
			original.Section.EmbeddedConfig = EmbeddedConfig{Upstream: test.upstream, DialTimeout: 2 * time.Second}
			original.Section.AllowTLD = []string{"ygg", "a"}
			for _, input := range []any{original, &original} {
				data, err := config.Encode(input, tomlFormat{})
				if err != nil {
					t.Fatal(err)
				}
				for _, expected := range []string{
					"# Listen address.", `listen = ":5080"`, `shutdown_timeout = "500ms"`,
					"# Proxy settings.", "[section]", "# Connection timeout.", `dial_timeout = "2s"`,
				} {
					if !strings.Contains(string(data), expected) {
						t.Errorf("TOML is missing %q:\n%s", expected, data)
					}
				}
				for _, unexpected := range []string{"ignored", "optional", "embedded_config"} {
					if strings.Contains(string(data), unexpected) {
						t.Errorf("TOML contains %q:\n%s", unexpected, data)
					}
				}
				var decoded testConfig
				if err := config.Decode(data, &decoded, tomlFormat{}); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(decoded, original) {
					t.Errorf("round trip = %+v, want %+v", decoded, original)
				}
			}
		})
	}
}

func TestDecodePreservesDefaultsAndClearsURL(t *testing.T) {
	for _, test := range []struct {
		name string
		data string
		want string
	}{
		{name: "missing", want: "http://proxy.example:8080"},
		{name: "empty", data: "[section]\nupstream = ''\n"},
		{name: "replaced", data: "[section]\nupstream = 'socks5://other.example:1080'\n", want: "socks5://other.example:1080"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := testConfig{HTTPAddress: ":5080", ShutdownTimeout: time.Second}
			cfg.Section.EmbeddedConfig = EmbeddedConfig{
				Upstream:    &url.URL{Scheme: "http", Host: "proxy.example:8080"},
				DialTimeout: 2 * time.Second,
			}
			if err := config.Decode([]byte("shutdown_timeout = '750ms'\n"+test.data), &cfg, tomlFormat{}); err != nil {
				t.Fatal(err)
			}
			if cfg.HTTPAddress != ":5080" || cfg.ShutdownTimeout != 750*time.Millisecond || cfg.Section.DialTimeout != 2*time.Second {
				t.Fatalf("unexpected decoded config: %+v", cfg)
			}
			if test.want == "" {
				if cfg.Section.Upstream != nil {
					t.Fatalf("Upstream = %v, want nil", cfg.Section.Upstream)
				}
			} else if cfg.Section.Upstream == nil || cfg.Section.Upstream.String() != test.want {
				t.Fatalf("Upstream = %v, want %s", cfg.Section.Upstream, test.want)
			}
		})
	}
}

func TestConfigErrors(t *testing.T) {
	for _, data := range []string{
		"[", "shutdown_timeout = 'invalid'", "[section]\nupstream = 'http://%zz'", "listen = []",
		"unknown = true", "ignored = 'value'", "Listen = '127.0.0.1:8080'",
		"[other]\n", "[Section]\n", "[section]\nUpstream = 'http://proxy.example:8080'",
	} {
		t.Run(data, func(t *testing.T) {
			var cfg testConfig
			if err := config.Decode([]byte(data), &cfg, tomlFormat{}); err == nil {
				t.Fatalf("Decode accepted %q", data)
			}
		})
	}
	if err := config.Decode(nil, testConfig{}, tomlFormat{}); err == nil {
		t.Fatal("Decode accepted a non-pointer result")
	}
	if _, err := config.Encode(struct{ Value chan int }{Value: make(chan int)}, tomlFormat{}); err == nil {
		t.Fatal("Encode accepted an unsupported TOML value")
	}
}
