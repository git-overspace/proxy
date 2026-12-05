package main

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type processOutput struct {
	mu    sync.Mutex
	data  bytes.Buffer
	ready chan struct{}
	once  sync.Once
}

func (w *processOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.data.Write(p)
	if strings.Contains(w.data.String(), "Establishing listening on ") {
		w.once.Do(func() { close(w.ready) })
	}
	return n, err
}

func (w *processOutput) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.data.String()
}

func TestCLIProcessLifecycle(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "overproxy")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-cover", "-covermode=atomic", "-coverpkg=git.overspace/proxy/cmd", "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, output)
	}
	coverDir := os.Getenv("OVERSPACE_CLI_COVERDIR")
	if coverDir == "" {
		coverDir = t.TempDir()
	}
	if err := os.MkdirAll(coverDir, 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	for _, tt := range []struct {
		name   string
		args   []string
		exit   int
		want   string
		signal os.Signal
		save   bool
	}{
		{name: "help", args: []string{"-h"}, want: "Usage:"},
		{name: "unknown flag", args: []string{"-unknown"}, exit: 2, want: "flag provided but not defined"},
		{name: "positional argument", args: []string{"unexpected"}, exit: 1, want: "Usage:"},
		{name: "missing config", args: []string{"-conf", "missing.toml"}, exit: 1, want: "Cannot load config:"},
		{name: "invalid address", args: []string{"-addr", "127.0.0.1:65536"}, exit: 1, want: "-addr"},
		{name: "invalid proxy", args: []string{"-proxy", "missing-port"}, exit: 1, want: "-proxy"},
		{name: "occupied address", args: []string{"-addr", listener.Addr().String(), "-proxy="}, exit: 1, want: "Fail app: listen:"},
		{name: "interrupt", args: []string{"-addr", "127.0.0.1:0", "-proxy="}, want: "Shutting down ...", signal: os.Interrupt},
		{name: "terminate and save", args: []string{"-addr", "127.0.0.1:0", "-proxy=", "-conf-save"}, want: "Configurations saved to file:", signal: syscall.SIGTERM, save: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.signal != nil && runtime.GOOS == "windows" {
				t.Skip("Unix process signals are unavailable")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			home := t.TempDir()
			command := exec.CommandContext(ctx, binary, tt.args...)
			command.Dir = t.TempDir()
			command.Env = append(os.Environ(), "HOME="+home, "HTTP_PROXY=", "http_proxy=", "GOCOVERDIR="+coverDir)
			output := &processOutput{ready: make(chan struct{})}
			command.Stdout, command.Stderr = output, output
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- command.Wait() }()
			if tt.signal != nil {
				select {
				case <-output.ready:
					if err := command.Process.Signal(tt.signal); err != nil {
						t.Fatal(err)
					}
				case err := <-done:
					t.Fatalf("CLI stopped before listening: %v\n%s", err, output.String())
				case <-ctx.Done():
					t.Fatalf("CLI did not start: %s", output.String())
				}
			}
			err := <-done
			if ctx.Err() != nil {
				t.Fatalf("CLI timed out: %s", output.String())
			}
			if got := command.ProcessState.ExitCode(); got != tt.exit {
				t.Fatalf("exit = %d (%v); want %d\n%s", got, err, tt.exit, output.String())
			}
			if !strings.Contains(output.String(), tt.want) {
				t.Fatalf("output missing %q:\n%s", tt.want, output.String())
			}
			if tt.save {
				data, err := os.ReadFile(filepath.Join(home, ".config", "overproxy", "config.toml"))
				if err != nil || !bytes.Contains(data, []byte("127.0.0.1:0")) {
					t.Fatalf("saved config = %q, %v", data, err)
				}
			}
		})
	}
}
