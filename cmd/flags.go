package main

import (
	"cmp"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"

	app "git.overspace/proxy/internal/config"
	"git.overspace/utils/config"
)

var flagAddress string
var flagConfig string

// initFlags инициализирует разбор флагов командной строки.
func initFlags(appName string, usage func(string) func()) string {
	if name := filepath.Base(os.Args[0]); name != "cmd" {
		appName = name
	}
	flag.Usage = usage(appName)
	flag.StringVar(&flagAddress, "addr", "[::1]:8080", "HTTP proxy listen address")
	flag.StringVar(&flagConfig, "conf", "", "configuration file path")
	flag.CommandLine.Parse(os.Args[1:])
	if flag.NArg() > 0 {
		flag.Usage()
		os.Exit(1)
	}
	return cmp.Or(flagConfig, config.Filename(appName))
}

// isFlagSet возвращает истину если флаг был задан.
func isFlagSet(name string) bool {
	var set bool
	flag.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}

// applyFlags применяет флаги переопределяя конфигурацию.
func applyFlags(cfg *app.Config) error {
	if flagAddress != "" && (isFlagSet("addr") || cfg.Address == "") {
		if _, err := net.ResolveTCPAddr("tcp", flagAddress); err != nil {
			return fmt.Errorf("`-addr` flag: wrong value")
		}
		cfg.Address = flagAddress
	}
	return nil
}
