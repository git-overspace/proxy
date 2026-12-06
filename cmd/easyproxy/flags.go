package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"

	"git.overspace/proxy/internal/utils"
)

var flagAddress string
var flagProxy string

// initFlags инициализирует разбор флагов командной строки.
func initFlags() {
	var proxyDefault, proxyDefaultRedacted string
	if systemProxy := utils.SystemProxy(); systemProxy != nil {
		proxyDefault = systemProxy.String()
		proxyDefaultRedacted = systemProxy.Redacted()
	}

	flag.Usage = flagsUsage()
	flag.StringVar(&flagAddress, "addr", "[::1]:8080", "HTTP proxy listen address")
	flag.StringVar(&flagProxy, "proxy", proxyDefault, "upstream proxy URL (http, https, socks5, socks5h)")
	flag.Lookup("proxy").DefValue = proxyDefaultRedacted
	flag.CommandLine.Parse(os.Args[1:])
	if flag.NArg() > 0 {
		flag.Usage()
		os.Exit(1)
	}
}

// applyFlags применяет флаги переопределяя конфигурационные параметры.
func applyFlags(cfg *Config) error {
	var addressSet, proxySet bool
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "addr":
			addressSet = true
		case "proxy":
			proxySet = true
		}
	})
	if flagAddress != "" && (addressSet || cfg.Address == "") {
		if _, err := net.ResolveTCPAddr("tcp", flagAddress); err != nil {
			return fmt.Errorf("`-addr` flag: wrong value")
		}
		cfg.Address = flagAddress
	}
	if proxySet {
		if !slices.Contains([]string{"0", "n", "no"}, strings.ToLower(flagProxy)) {
			if u, err := utils.ValidateProxyURL(flagProxy); err == nil {
				cfg.ProxyURL = u
			} else {
				return fmt.Errorf("`-proxy` flag: %w", err)
			}
		} else {
			cfg.ProxyURL = nil
		}
	} else if cfg.ProxyURL == nil {
		cfg.ProxyURL, _ = utils.ValidateProxyURL(flagProxy)
	}
	return nil
}
