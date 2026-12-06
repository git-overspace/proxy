package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"git.overspace/proxy"
	"git.overspace/proxy/simple"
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
	if err := run(signalCtx, cfg, log.Default()); err != nil {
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
		fmt.Println()
	}
}

// run запускает сервер и останавливает его при отмене ctx или ошибке обслуживания.
func run(ctx context.Context, cfg *Config, log *log.Logger) (runErr error) {
	// Создание сервера.
	srv, err := proxy.New(simple.Proxy, cfg, log)
	if err != nil {
		return fmt.Errorf("create: %w", err)
	}
	defer func() {
		runErr = errors.Join(runErr, srv.Close())
	}()

	// Запуск сервера.
	listener, err := net.Listen("tcp", cfg.Address)
	if err != nil {
		return fmt.Errorf("listen: %v", err)
	}
	log.Printf("Starting listen on %s", cfg.Address)
	srvDone := srv.AsyncServe(listener)

	// Ожидание завершения контекста или ошибки основного компонента
	select {
	case err := <-srvDone:
		if err != nil {
			return fmt.Errorf("serve: %w", err)
		}
	case <-ctx.Done():
		log.Print("Shutting down ...")
		ctx, cancel := context.WithTimeout(context.Background(), max(cfg.ShutdownTimeout, time.Millisecond*500))
		defer cancel()
		return srv.Shutdown(ctx)
	}
	return nil
}
