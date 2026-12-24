package simple

import (
	"net/url"
	"strings"
	"testing"
)

func TestNewRejectsInvalidProxyURL(t *testing.T) {
	cfg := &Config{ProxyURL: &url.URL{Scheme: "ftp", Host: "proxy.example:3128"}}
	h, err := New(cfg, nil)
	if h != nil || err == nil || !strings.HasPrefix(err.Error(), "config: ") || !strings.Contains(err.Error(), "unsupported proxy scheme") {
		t.Fatalf("New() = %v, %v; want nil handler and an unsupported proxy scheme error", h, err)
	}
}
