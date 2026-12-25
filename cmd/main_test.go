//go:build unix

package main

import (
	"bufio"
	"context"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestMainStopsOnSignal(t *testing.T) {
	const runMain = "OVERPROXY_TEST_RUN_MAIN"
	if os.Getenv(runMain) == "1" {
		os.Args = append(os.Args[:1], flag.Args()...)
		main()
		return
	}

	for _, signal := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(signal.String(), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			configFile := filepath.Join(t.TempDir(), "settings", "config.toml")
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMainStopsOnSignal$", "--", "-conf", configFile, "-addr", "127.0.0.1:0")
			cmd.Env = append(cmd.Environ(), runMain+"=1")
			stderr, err := cmd.StderrPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			}()

			output := bufio.NewReader(stderr)
			var startupLog strings.Builder
			for {
				line, err := output.ReadString('\n')
				startupLog.WriteString(line)
				if err != nil {
					t.Fatalf("listener did not start: log = %q, error = %v", startupLog.String(), err)
				}
				if strings.Contains(line, "Establishing listening on ") {
					break
				}
			}
			if _, err := os.Stat(configFile); err != nil {
				t.Fatalf("generated configuration: %v", err)
			}
			if err := cmd.Process.Signal(signal); err != nil {
				t.Fatal(err)
			}
			stopped, err := io.ReadAll(output)
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err != nil {
				t.Fatalf("process did not exit successfully after %s: %v; stderr: %s", signal, err, stopped)
			}
		})
	}
}
