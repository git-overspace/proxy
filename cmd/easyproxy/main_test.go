package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCLI(t *testing.T) {
	const child = "EASYPROXY_TEST_PROCESS"
	if os.Getenv(child) == "1" {
		os.Args = append([]string{"easyproxy"}, os.Args[3:]...)
		flag.CommandLine = flag.NewFlagSet("easyproxy", flag.ExitOnError)
		flag.CommandLine.Usage = func() { flag.Usage() }
		main()
		return
	}

	cli := func(ctx context.Context, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestCLI$", "--"}, args...)...)
		cmd.Env = append(os.Environ(), child+"=1", "HTTP_PROXY=http://user:test-password@proxy.test:3128", "http_proxy=")
		return cmd
	}

	for _, tt := range []struct {
		name string
		args []string
		code int
		want []string
	}{
		{name: "help", args: []string{"-h"}, want: []string{"easyproxy FLAGS", "-addr", "-proxy", "http://user:xxxxx@proxy.test:3128"}},
		{name: "unknown flag", args: []string{"-unknown"}, code: 2, want: []string{"flag provided but not defined"}},
		{name: "positional argument", args: []string{"unexpected"}, code: 1, want: []string{"Usage:"}},
		{name: "invalid address", args: []string{"-addr", "127.0.0.1:65536"}, code: 1, want: []string{"Cannot load config:", "-addr"}},
		{name: "invalid proxy", args: []string{"-proxy", "http://proxy.test"}, code: 1, want: []string{"Cannot load config:", "-proxy"}},
		{name: "unsupported proxy scheme", args: []string{"-proxy", "socks4://user:test-password@proxy.test:1080"}, code: 1, want: []string{"Cannot load config:", "unsupported proxy scheme"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			output, err := cli(ctx, tt.args...).CombinedOutput()
			var code int
			if err != nil {
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) {
					t.Fatalf("start CLI: %v", err)
				}
				code = exitErr.ExitCode()
			}
			if code != tt.code {
				t.Fatalf("CLI exited with %d, want %d:\n%s", code, tt.code, output)
			}
			for _, want := range tt.want {
				if !strings.Contains(string(output), want) {
					t.Errorf("CLI output missing %q:\n%s", want, output)
				}
			}
			if strings.Contains(string(output), "test-password") {
				t.Error("CLI output includes the proxy password")
			}
		})
	}

	t.Run("listen failure", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		output, err := cli(ctx, "-addr", listener.Addr().String(), "-proxy=0").CombinedOutput()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 || !strings.Contains(string(output), "Fail app: listen:") {
			t.Fatalf("CLI listen failure = %v:\n%s", err, output)
		}
	})

	t.Run("SIGTERM", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("sending SIGTERM requires Unix process signals")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		cmd := cli(ctx, "-addr", "127.0.0.1:0", "-proxy=0")
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		var output strings.Builder
		var signalErr error
		var signaled bool
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := scanner.Text()
			output.WriteString(line)
			output.WriteByte('\n')
			if _, addr, found := strings.Cut(line, "Starting listen on "); !signaled && found {
				conn, err := net.DialTimeout("tcp", addr, time.Second)
				if err != nil {
					t.Fatalf("cannot connect to the logged address %q: %v", addr, err)
				}
				conn.Close()
				signaled = true
				signalErr = cmd.Process.Signal(syscall.SIGTERM)
			}
		}
		waitErr := cmd.Wait()
		if !signaled || signalErr != nil || scanner.Err() != nil || waitErr != nil {
			t.Fatalf("CLI termination: signaled = %t, signal = %v, read = %v, wait = %v\n%s", signaled, signalErr, scanner.Err(), waitErr, output.String())
		}
		if !strings.Contains(output.String(), "Shutting down ...") {
			t.Fatalf("CLI did not report shutdown:\n%s", output.String())
		}
	})
}

func TestLoadConfig(t *testing.T) {
	for _, tt := range []struct {
		name        string
		args        []string
		envProxy    string
		wantAddress string
		wantProxy   string
		wantError   string
	}{
		{name: "defaults", wantAddress: "[::1]:8080"},
		{name: "empty address preserves default", args: []string{"-addr="}, wantAddress: "[::1]:8080"},
		{name: "environment default", envProxy: "env.test:3128", wantAddress: "[::1]:8080", wantProxy: "http://env.test:3128"},
		{name: "explicit flags override defaults", args: []string{"-addr", "127.0.0.1:0", "-proxy", "cli.test:8080"}, envProxy: "env.test:3128", wantAddress: "127.0.0.1:0", wantProxy: "http://cli.test:8080"},
		{name: "HTTPS from environment", envProxy: "https://env.test:8443", wantAddress: "[::1]:8080", wantProxy: "https://env.test:8443"},
		{name: "explicit SOCKS5", args: []string{"-proxy=socks5h://cli.test:1080"}, wantAddress: "[::1]:8080", wantProxy: "socks5h://cli.test:1080"},
		{name: "unsupported environment proxy is ignored", envProxy: "socks4://env.test:1080", wantAddress: "[::1]:8080"},
		{name: "zero disables environment default", args: []string{"-proxy=0"}, envProxy: "env.test:3128", wantAddress: "[::1]:8080"},
		{name: "n disables environment default", args: []string{"-proxy=n"}, envProxy: "env.test:3128", wantAddress: "[::1]:8080"},
		{name: "no disables environment default", args: []string{"-proxy=no"}, envProxy: "env.test:3128", wantAddress: "[::1]:8080"},
		{name: "uppercase NO disables environment default", args: []string{"-proxy=NO"}, envProxy: "env.test:3128", wantAddress: "[::1]:8080"},
		{name: "n-prefixed host works without scheme", args: []string{"-proxy=Node.test:3128"}, envProxy: "env.test:3128", wantAddress: "[::1]:8080", wantProxy: "http://node.test:3128"},
		{name: "empty proxy is invalid", args: []string{"-proxy="}, envProxy: "env.test:3128", wantError: "-proxy"},
		{name: "invalid address", args: []string{"-addr", "127.0.0.1:65536"}, wantError: "-addr"},
		{name: "proxy without port", args: []string{"-proxy", "http://proxy.test"}, wantError: "-proxy"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			originalArgs, originalFlags, originalUsage := os.Args, flag.CommandLine, flag.Usage
			originalAddress, originalProxy := flagAddress, flagProxy
			t.Cleanup(func() {
				os.Args, flag.CommandLine, flag.Usage = originalArgs, originalFlags, originalUsage
				flagAddress, flagProxy = originalAddress, originalProxy
			})
			os.Args = append([]string{"easyproxy"}, tt.args...)
			flag.CommandLine = flag.NewFlagSet("easyproxy", flag.ExitOnError)
			t.Setenv("HTTP_PROXY", tt.envProxy)
			t.Setenv("http_proxy", "")

			initFlags()
			cfg, err := loadConfig()
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("loadConfig() error = %v, want %s error", err, tt.wantError)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var gotProxy string
			if cfg.ProxyURL != nil {
				gotProxy = cfg.ProxyURL.String()
			}
			if cfg.Address != tt.wantAddress || gotProxy != tt.wantProxy {
				t.Errorf("loadConfig() = address %q, proxy %q; want %q, %q", cfg.Address, gotProxy, tt.wantAddress, tt.wantProxy)
			}
		})
	}
}
