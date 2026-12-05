package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	app "git.overspace/proxy/internal"
)

func main() {
	appName := initFlags()
	logger := log.Default()
	cfg, err := loadConfig(appName, logger)
	if err != nil {
		log.Fatalf("Cannot load config: %v", err)
	}
	applyFlags(cfg)

	// Работа приложения будет прерывается по сигналу.
	signalCtx, cancelSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancelSignal()

	// Запуск приложения
	if err := app.Run(signalCtx, cfg, logger); err != nil {
		log.Fatalf("Fail app: %v", err)
	}
}
