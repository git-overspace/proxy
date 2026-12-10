package selective

import (
	"errors"
	"io"
	"log"
	"maps"
	"testing"

	"git.overspace/proxy/selective/selector"
	logger "git.overspace/utils/log"
)

func TestNewUsesCustomSelector(t *testing.T) {
	wantRules := map[string]string{"example.test": "HTTP/451"}
	wantErr := errors.New("custom selector failed")
	var calls int
	factory := func(rules map[string]string) (selector.Selector, error) {
		calls++
		if !maps.Equal(rules, wantRules) {
			t.Errorf("selector rules = %v, want %v", rules, wantRules)
		}
		return nil, wantErr
	}
	cfg := Config{Rules: wantRules}
	logger := logger.New(log.New(io.Discard, "", 0), log.New(io.Discard, "", 0))
	srv, err := New(cfg, logger, WithSelector(factory))
	if srv != nil || !errors.Is(err, wantErr) || calls != 1 {
		t.Fatalf("New() = %v, %v; custom factory called %d times", srv, err, calls)
	}
}
