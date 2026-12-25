package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"git.overspace/proxy/internal/app"
)

func main() {
	logger := log.Default()
	// Инициализация флагов и загрузка конфигурации.
	configFile := initFlags("overproxy", func(appName string) func() {
		return func() {
			w := flag.CommandLine.Output()
			fmt.Fprintf(w, "OverProxy is a selective HTTP-proxy server.\n")
			fmt.Fprintf(w, "\nUsage:\n\t%s FLAGS...\n", appName)
			fmt.Fprintf(w, "\nFlags:\n")
			flag.PrintDefaults()
			fmt.Fprintln(w)
		}
	})
	config, err := loadConfig(configFile)
	if err != nil {
		log.Fatalf("Cannot load config: %v", err)
	}
	logger.Printf("Used config file %s", configFile)

	// Работа приложения будет прерывается по сигналу.
	signalCtx, cancelSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancelSignal()

	// Запуск приложения
	if err := app.Run(signalCtx, config, logger); err != nil {
		log.Fatalf("Error: %v", err)
	}
}
