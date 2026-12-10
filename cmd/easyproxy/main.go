package main

import (
	"context"
	"flag"
	"fmt"
	"log"

	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	logger "git.overspace/utils/log"
)

func main() {
	initFlags()
	// Загрузка конфигурации
	cfg, err := loadConfig()
	if err != nil {
		log.Fatalf("Cannot load config: %v", err)
	}

	// Работа приложения будет прерывается по сигналу.
	signalCtx, cancelSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancelSignal()

	// Запуск приложения
	if err := run(signalCtx, cfg, logger.Default()); err != nil {
		log.Fatalf("Fail app: %v", err)
	}
}

// flagsUsage формирует вывод "подсказки".
func flagsUsage() func() {
	appName := filepath.Base(os.Args[0])
	return func() {
		w := flag.CommandLine.Output()
		fmt.Fprintf(w, "Easy HTTP-proxy.\n")
		fmt.Fprintf(w, "\nUsage:\n\t%s FLAGS...\n", appName)
		fmt.Fprintf(w, "\nFlags:\n")
		flag.PrintDefaults()
		fmt.Fprintln(w)
	}
}
