package selective

import (
	"maps"
	"testing"
)

func TestNewPreservesConfiguredRules(t *testing.T) {
	for _, tt := range []struct {
		name, value string
		valid       bool
	}{
		{name: "valid rule", value: "HTTP/451", valid: true},
		{name: "invalid rule", value: "INVALID"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{Rules: map[string]string{"example.test": tt.value}}
			want := maps.Clone(cfg.Rules)
			srv, err := New(cfg, nil)
			if srv != nil {
				t.Cleanup(func() { srv.Close() })
			}
			if (srv != nil) != tt.valid || (err == nil) != tt.valid {
				t.Errorf("New() = %v, %v; valid configuration = %t", srv, err, tt.valid)
			}
			if !maps.Equal(cfg.Rules, want) {
				t.Errorf("New() changed Rules: got %v, want %v", cfg.Rules, want)
			}
		})
	}
}
