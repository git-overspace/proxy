package internal

import (
	"reflect"
	"testing"
	"time"
)

func TestConfigRunConfig(t *testing.T) {
	for _, tt := range []struct {
		name      string
		input     Config
		address   string
		timeout   time.Duration
		wantError bool
	}{
		{name: "defaults", address: "[::1]:5080", timeout: 500 * time.Millisecond},
		{name: "custom", input: Config{ListenAddress: "127.0.0.1:0", ShutdownTimeout: time.Second}, address: "127.0.0.1:0", timeout: time.Second},
		{name: "negative timeout", input: Config{ShutdownTimeout: -time.Second}, address: "[::1]:5080", timeout: 500 * time.Millisecond},
		{name: "short timeout", input: Config{ShutdownTimeout: time.Millisecond}, address: "[::1]:5080", timeout: 500 * time.Millisecond},
		{name: "minimum timeout", input: Config{ShutdownTimeout: 500 * time.Millisecond}, address: "[::1]:5080", timeout: 500 * time.Millisecond},
		{name: "missing port", input: Config{ListenAddress: "127.0.0.1"}, wantError: true},
		{name: "invalid port", input: Config{ListenAddress: "127.0.0.1:65536"}, wantError: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			input := tt.input
			got, err := input.runConfig()
			if (err != nil) != tt.wantError {
				t.Fatalf("runConfig() error = %v, want error %v", err, tt.wantError)
			}
			if !reflect.DeepEqual(input, tt.input) {
				t.Fatalf("runConfig() changed input: got %+v, want %+v", input, tt.input)
			}
			if !tt.wantError && (got.listenAddress != tt.address || got.shutdownTimeout != tt.timeout) {
				t.Fatalf("runConfig() = %+v, want address %q, timeout %v", got, tt.address, tt.timeout)
			}
		})
	}
}
