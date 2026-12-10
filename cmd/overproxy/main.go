package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	logger "git.overspace/utils/log"
)

func main() {
	initFlags()
	logger := logger.Default()
	// Загрузка конфигурации
	cfg, err := loadConfig(logger)
	if err != nil {
		log.Fatalf("Cannot load config: %v", err)
	}

	// Работа приложения будет прерывается по сигналу.
	signalCtx, cancelSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancelSignal()

	// Запуск приложения
	if err := run(signalCtx, cfg, logger); err != nil {
		log.Fatalf("Fail app: %v", err)
	}
}
