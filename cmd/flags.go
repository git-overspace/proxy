package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"git.overspace/proxy"
	app "git.overspace/proxy/internal"
)

var flagAddress string
var flagProxy string
var flagConfig string
var flagConfigSave bool

// flagsUsage формирует вывод "подсказки".
func flagsUsage(appName string) func() {
	return func() {
		w := flag.CommandLine.Output()
		fmt.Fprintf(w, "Simple HTTP-proxy.\n")
		fmt.Fprintf(w, "\nUsage:\n\t%s FLAGS...\n", appName)
		fmt.Fprintf(w, "\nFlags:\n")
		flag.PrintDefaults()
		fmt.Println()
	}
}

// initFlags инициализирует разбор флагов командной строки.
func initFlags() string {
	appName := filepath.Base(os.Args[0])
	if appName == "cmd" {
		appName = "overproxy"
	}
	flag.Usage = flagsUsage(appName)
	flag.StringVar(&flagAddress, "addr", "[::1]:8080", "HTTP proxy listen address")
	flag.StringVar(&flagConfig, "conf", "", "configuration file path")
	flag.BoolVar(&flagConfigSave, "conf-save", false, "flag to save configuration file")
	flag.StringVar(&flagProxy, "proxy", systemProxy(false), "upstream HTTP proxy URL")
	flag.Lookup("proxy").DefValue = systemProxy(true)
	flag.CommandLine.Parse(os.Args[1:])
	if flag.NArg() > 0 {
		flag.Usage()
		os.Exit(1)
	}
	return appName
}

// возвращает возвращает системный прокси, если задан
func systemProxy(redacted bool) string {
	systemProxy := os.Getenv("HTTP_PROXY")
	if systemProxy == "" {
		systemProxy = os.Getenv("http_proxy")
	}
	if systemProxyURL, err := proxy.ValidateProxyURL(systemProxy); err == nil &&
		(systemProxyURL.Scheme == "" || systemProxyURL.Scheme == "http") {
		if systemProxyURL.Scheme == "" {
			systemProxyURL.Scheme = "http"
		}
		if redacted {
			return systemProxyURL.Redacted()
		}
		return systemProxyURL.String()
	}
	return ""
}

// applyFlags применяет флаги переопределяя конфигурационные параметры.
func applyFlags(cfg *app.Config) error {
	var addressSet, proxySet bool
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "addr" {
			addressSet = true
		} else if f.Name == "proxy" {
			proxySet = true
		}
	})
	if flagAddress != "" && (addressSet || cfg.ListenAddress == "") {
		if _, err := net.ResolveTCPAddr("tcp", flagAddress); err != nil {
			return fmt.Errorf("`-addr` flag: wrong value")
		}
		cfg.ListenAddress = flagAddress
	}
	if proxySet {
		if flagProxy != "" {
			if u, err := proxy.ValidateProxyURL(flagProxy); err == nil {
				cfg.ProxyURL = u
			} else {
				return fmt.Errorf("`-proxy` flag: wrong value")
			}
		} else {
			cfg.ProxyURL = nil
		}
	} else if cfg.ProxyURL == nil {
		cfg.ProxyURL, _ = proxy.ValidateProxyURL(flagProxy)
	}

	return nil
}
