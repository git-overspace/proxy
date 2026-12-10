package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	logger "git.overspace/utils/log"
)

func TestCLI(t *testing.T) {
	const child = "OVERPROXY_TEST_PROCESS"
	if os.Getenv(child) == "1" {
		os.Args = append([]string{"overproxy"}, os.Args[3:]...)
		flag.CommandLine = flag.NewFlagSet("overproxy", flag.ExitOnError)
		flag.CommandLine.Usage = func() { flag.Usage() }
		main()
		return
	}

	cli := func(t *testing.T, args ...string) *exec.Cmd {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		t.Cleanup(cancel)
		cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestCLI$", "--"}, args...)...)
		cmd.Dir = t.TempDir()
		home := t.TempDir()
		cmd.Env = append(os.Environ(), child+"=1", "HOME="+home, "USERPROFILE="+home,
			"HTTP_PROXY=http://user:test-password@proxy.test:3128", "http_proxy=")
		return cmd
	}

	t.Run("help lists selective proxy flags", func(t *testing.T) {
		output, err := cli(t, "-h").CombinedOutput()
		if err != nil {
			t.Fatalf("help: %v\n%s", err, output)
		}
		for _, want := range []string{"overproxy FLAGS", "-addr", "-conf"} {
			if !strings.Contains(string(output), want) {
				t.Errorf("help is missing %q:\n%s", want, output)
			}
		}
		if strings.Contains(string(output), "\n  -proxy ") || strings.Contains(string(output), "proxy.test:3128") {
			t.Errorf("help advertised an unused proxy setting:\n%s", output)
		}
	})

	for _, tt := range []struct {
		name, diagnostic, document string
		args                       []string
		code                       int
	}{
		{name: "removed save flag", args: []string{"-conf-save"}, diagnostic: "flag provided but not defined: -conf-save", code: 2},
		{name: "removed upstream flag", args: []string{"-proxy=0"}, diagnostic: "flag provided but not defined: -proxy", code: 2},
		{name: "unexpected argument", args: []string{"unexpected"}, diagnostic: "Usage:", code: 1},
		{name: "missing configuration", args: []string{"-conf=missing.toml"}, diagnostic: "config file missing.toml not found", code: 1},
		{name: "invalid TOML address", document: "address = '127.0.0.1:65536'\n", diagnostic: "wrong address", code: 1},
		{name: "invalid default rule", args: []string{"-addr=127.0.0.1:0"}, document: "[rules]\n'*' = 'HTTP/200'\n", diagnostic: "default rule:", code: 1},
		{name: "unsupported upstream scheme", document: "[rules]\n'example.test' = 'PROXY=socks4://proxy.test:1080'\n", diagnostic: "unsupported proxy scheme", code: 1},
		{name: "invalid domain rule", document: "[rules]\n'*.example.test' = 'DIRECT'\n", diagnostic: "invalid domain name", code: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			args := tt.args
			if tt.document != "" {
				path := filepath.Join(t.TempDir(), "config.toml")
				if err := os.WriteFile(path, []byte(tt.document), 0o600); err != nil {
					t.Fatal(err)
				}
				args = append(args, "-conf", path)
			}
			output, err := cli(t, args...).CombinedOutput()
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != tt.code ||
				!strings.Contains(string(output), tt.diagnostic) {
				t.Fatalf("exit: %v; want code %d and %q\n%s", err, tt.code, tt.diagnostic, output)
			}
			if strings.Contains(string(output), "Starting listen") {
				t.Fatalf("server listened with invalid input:\n%s", output)
			}
		})
	}

	t.Run("SIGTERM closes active CONNECT after shutdown timeout", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("sending SIGTERM requires Unix process signals")
		}
		const target = "192.0.2.10:443"
		upstreamClosed := make(chan error, 1)
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodConnect || r.Host != target {
				t.Errorf("upstream request = %s %s, want CONNECT %s", r.Method, r.Host, target)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			conn, rw, err := http.NewResponseController(w).Hijack()
			if err != nil {
				upstreamClosed <- err
				return
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err = io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err == nil {
				_, err = io.Copy(conn, rw.Reader)
			}
			upstreamClosed <- err
		}))
		defer upstream.Close()

		path := filepath.Join(t.TempDir(), "config.toml")
		const shutdownTimeout = 100 * time.Millisecond
		document := "address = '127.0.0.1:65536'\nshutdown_timeout = '" + shutdownTimeout.String() + "'\n" +
			"[rules]\n'192.0.2.10/32' = 'PROXY=" + upstream.URL + "'\n"
		if err := os.WriteFile(path, []byte(document), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := cli(t, "-conf", path, "-addr", "127.0.0.1:0")
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if cmd.ProcessState == nil {
				cmd.Process.Kill()
				cmd.Wait()
			}
		})
		var output strings.Builder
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
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(5 * time.Second))
				if _, err := io.WriteString(conn, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n"); err != nil {
					t.Fatal(err)
				}
				tunnel := bufio.NewReader(conn)
				response, err := http.ReadResponse(tunnel, &http.Request{Method: http.MethodConnect})
				if err != nil {
					t.Fatal(err)
				}
				if response.StatusCode != http.StatusOK {
					t.Fatalf("CONNECT response = %s", response.Status)
				}
				if _, err := io.WriteString(conn, "ping"); err != nil {
					t.Fatal(err)
				}
				var reply [4]byte
				if _, err := io.ReadFull(tunnel, reply[:]); err != nil || string(reply[:]) != "ping" {
					t.Fatalf("CONNECT reply = %q, %v; want ping", reply, err)
				}
				stopStarted := time.Now()
				if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
					t.Fatal(err)
				}
				signaled = true
				if _, err := tunnel.ReadByte(); !errors.Is(err, io.EOF) {
					t.Fatalf("client connection after shutdown = %v, want EOF", err)
				}
				if time.Since(stopStarted) < shutdownTimeout {
					t.Fatal("CLI closed the tunnel before the graceful shutdown timeout elapsed")
				}
			}
		}
		waitErr := cmd.Wait()
		if !signaled || scanner.Err() != nil || waitErr != nil ||
			!strings.Contains(output.String(), "Shutting down ...") {
			t.Fatalf("termination: signaled = %t, read = %v, wait = %v\n%s", signaled, scanner.Err(), waitErr, output.String())
		}
		if !strings.Contains(output.String(), "Loaded configuration from: "+path) {
			t.Errorf("CLI did not report the loaded configuration:\n%s", output.String())
		}
		select {
		case err := <-upstreamClosed:
			if err != nil {
				t.Fatalf("upstream connection after shutdown = %v, want clean EOF", err)
			}
		case <-time.After(time.Second):
			t.Fatal("upstream connection did not close")
		}
		unchanged, err := os.ReadFile(path)
		if err != nil || string(unchanged) != document {
			t.Fatalf("configuration changed: %q, %v", unchanged, err)
		}
	})
}

func TestRun(t *testing.T) {
	logger := logger.New(log.New(io.Discard, "", 0), log.New(io.Discard, "", 0))
	t.Run("listen failure", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		cfg := &Config{Address: listener.Addr().String(), Rules: map[string]string{}}
		var listenErr *net.OpError
		if err := run(t.Context(), cfg, logger); !errors.As(err, &listenErr) || listenErr.Op != "listen" {
			t.Fatalf("run() = %v, want wrapped listen error", err)
		}
	})
	t.Run("cancellation during startup", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		cfg := &Config{Address: "127.0.0.1:0", ShutdownTimeout: time.Second, Rules: map[string]string{}}
		if err := run(ctx, cfg, logger); err != nil {
			t.Fatalf("run() after cancellation = %v", err)
		}
	})
}
