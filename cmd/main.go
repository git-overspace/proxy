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
	cfg := app.Config{}

	// Работа приложения будет прерывается по сигналу.
	signalCtx, cancelSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancelSignal()

	// Запуск приложения
	if err := app.Run(signalCtx, &cfg, log.Default()); err != nil {
		log.Fatalf("Fail app: %v", err)
	}
}
