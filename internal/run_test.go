package internal

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

type addressWriter struct {
	addresses chan string
}

func (w addressWriter) Write(p []byte) (int, error) {
	const prefix = "Establishing listening on "
	if message := string(p); strings.HasPrefix(message, prefix) {
		w.addresses <- strings.TrimSpace(strings.TrimPrefix(message, prefix))
	}
	return len(p), nil
}

func TestRun(t *testing.T) {
	t.Run("invalid configuration", func(t *testing.T) {
		err := Run(context.Background(), &Config{ListenAddress: "127.0.0.1"}, log.New(io.Discard, "", 0))
		if err == nil || !strings.HasPrefix(err.Error(), "config: ") {
			t.Fatalf("Run() = %v, want configuration error", err)
		}
	})

	t.Run("HTTP requests and cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		addresses := make(chan string, 1)
		finished := make(chan error, 1)
		go func() {
			finished <- Run(ctx, &Config{ListenAddress: "127.0.0.1:0"}, log.New(addressWriter{addresses}, "", 0))
		}()
		t.Cleanup(func() {
			cancel()
			select {
			case err := <-finished:
				if err != nil {
					t.Errorf("Run() = %v, want nil after cancellation", err)
				}
			case <-time.After(5 * time.Second):
				t.Error("Run() did not stop after cancellation")
			}
		})
		var address string
		select {
		case address = <-addresses:
		case <-time.After(5 * time.Second):
			t.Fatal("server did not start")
		}
		transport := &http.Transport{DisableKeepAlives: true}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodConnect} {
			req, err := http.NewRequest(method, "http://"+address+"/example", nil)
			if err != nil {
				t.Fatal(err)
			}
			response, err := client.Do(req)
			if err != nil {
				t.Fatalf("%s request: %v", method, err)
			}
			body, err := io.ReadAll(response.Body)
			response.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != http.StatusNotImplemented || string(body) != "Not Implemented\n" {
				t.Errorf("%s response = %d %q, want 501 Not Implemented", method, response.StatusCode, body)
			}
		}
	})
}

func TestRunListenFailure(t *testing.T) {
	const addressEnv = "OVERSPACE_TEST_OCCUPIED_ADDRESS"
	if address := os.Getenv(addressEnv); address != "" {
		err := Run(context.Background(), &Config{ListenAddress: address}, log.New(io.Discard, "", 0))
		if err == nil || !strings.HasPrefix(err.Error(), "ingress: ") {
			t.Fatalf("Run() = %v, want listener error", err)
		}
		// Даём фоновой горутине завершиться после возврата ошибки.
		time.Sleep(100 * time.Millisecond)
		return
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, "-test.run=^TestRunListenFailure$", "-test.count=1")
	command.Env = append(os.Environ(), addressEnv+"="+listener.Addr().String())
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("listener failure crashed subprocess: %v\n%s", err, output)
	}
}
