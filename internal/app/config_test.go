package app

import (
	"testing"
	"time"

	"git.overspace/proxy/internal/config"
)

func TestRunConfigUsesDefaultShutdownTimeout(t *testing.T) {
	cfg := config.DefaultConfig()
	want := cfg.ShutdownTimeout
	cfg.ShutdownTimeout = 0
	got, err := runConfig(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got.shutdownTimeout != want {
		t.Errorf("shutdown timeout when omitted = %v, want generated default %v", got.shutdownTimeout, want)
	}
}

func TestRunConfigBoundsExplicitShutdownTimeout(t *testing.T) {
	for _, test := range []struct {
		input time.Duration
		want  time.Duration
	}{
		{input: 100 * time.Millisecond, want: 500 * time.Millisecond},
		{input: 500 * time.Millisecond, want: 500 * time.Millisecond},
		{input: time.Second, want: time.Second},
	} {
		cfg := Config{}
		cfg.Address = "127.0.0.1:0"
		cfg.ShutdownTimeout = test.input
		got, err := runConfig(&cfg)
		if err != nil {
			t.Fatal(err)
		}
		if got.shutdownTimeout != test.want {
			t.Errorf("shutdown timeout for %v = %v, want %v", test.input, got.shutdownTimeout, test.want)
		}
	}
}
