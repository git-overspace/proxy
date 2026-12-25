package selective_test

import (
	"strings"
	"testing"

	"git.overspace/proxy/selective"
)

func TestNewReportsConfigErrors(t *testing.T) {
	t.Run("missing configuration provider", func(t *testing.T) {
		h, err := selective.New(selective.DefaultSelector, nil, nil)
		if h != nil || err == nil || !strings.HasPrefix(err.Error(), "config: ") {
			t.Fatalf("New() = %v, %v; want a configuration error", h, err)
		}
	})

	t.Run("invalid default selector rules", func(t *testing.T) {
		cfg := &selective.Config{Rules: map[string]string{"example.test": "UNKNOWN"}}
		h, err := selective.New(selective.DefaultSelector, cfg, nil)
		if h != nil || err == nil || !strings.HasPrefix(err.Error(), "selector: ") {
			t.Fatalf("New() = %v, %v; want a default selector error", h, err)
		}
	})
}
