package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
)

var flagAddress string
var flagConfig string

func appName() string {
	if appName := filepath.Base(os.Args[0]); appName != "cmd" {
		return appName
	}
	return "overproxy"
}

// flagsUsage формирует вывод "подсказки".
func flagsUsage(appName string) func() {
	return func() {
		w := flag.CommandLine.Output()
		fmt.Fprintf(w, "Selective HTTP-proxy.\n")
		fmt.Fprintf(w, "\nUsage:\n\t%s FLAGS...\n", appName)
		fmt.Fprintf(w, "\nFlags:\n")
		flag.PrintDefaults()
		fmt.Fprintln(w)
	}
}

// initFlags инициализирует разбор флагов командной строки.
func initFlags() {
	flag.Usage = flagsUsage(appName())
	flag.StringVar(&flagAddress, "addr", "[::1]:8080", "HTTP proxy listen address")
	flag.StringVar(&flagConfig, "conf", "", "configuration file path")
	flag.CommandLine.Parse(os.Args[1:])
	if flag.NArg() > 0 {
		flag.Usage()
		os.Exit(1)
	}
}

// applyFlags применяет флаги переопределяя конфигурационные параметры.
func applyFlags(cfg *Config) error {
	var addressSet bool
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "addr" {
			addressSet = true
		}
	})
	if flagAddress != "" && (addressSet || cfg.Address == "") {
		if _, err := net.ResolveTCPAddr("tcp", flagAddress); err != nil {
			return fmt.Errorf("`-addr` flag: wrong value")
		}
		cfg.Address = flagAddress
	}
	return nil
}
