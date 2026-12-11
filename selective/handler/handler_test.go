package handler

import (
	"bufio"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"git.overspace/proxy/selective/config"
	"git.overspace/proxy/selective/rules"
)

type testSelector struct {
	addRule   func(string, string) error
	selectFor func(string) rules.Rule
}

func (s testSelector) AddRule(key, value string) error  { return s.addRule(key, value) }
func (testSelector) RemoveRule(string)                  {}
func (s testSelector) SelectFor(host string) rules.Rule { return s.selectFor(host) }

func TestNewLoadsRules(t *testing.T) {
	cfg := config.SelectiveConfig{Rules: map[string]string{
		"*":            "HTTP/451",
		"example.test": "DIRECT",
	}}
	loaded := make(map[string]string)
	h, err := New(testSelector{addRule: func(key, value string) error {
		loaded[key] = value
		return nil
	}}, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	if !maps.Equal(loaded, cfg.Rules) {
		t.Fatalf("loaded rules = %v, want %v", loaded, cfg.Rules)
	}
}

func TestNewRejectsInvalidRule(t *testing.T) {
	const key = "example.test"
	settings := config.SelectiveConfig{Rules: map[string]string{key: "INVALID"}}
	h, err := New(testSelector{addRule: func(string, string) error {
		return errors.New("invalid rule")
	}}, settings, nil)
	if h != nil || err == nil || !strings.Contains(err.Error(), key) {
		t.Fatalf("New() = %v, %v; want an error identifying rule %q", h, err, key)
	}
}

func TestHandlerRequestPolicy(t *testing.T) {
	upstream := &url.URL{Scheme: "http", Host: "proxy.test:3128"}
	selected := map[string]rules.Rule{
		"direct.test":  {Decision: rules.Direct},
		"via.test":     {Decision: rules.Upstream, Payload: upstream},
		"broken.test":  {Decision: rules.Error},
		"blocked.test": {Decision: rules.Error, Payload: http.StatusTooManyRequests},
	}
	var lookedUp []string
	proxyHandler, err := New(testSelector{selectFor: func(host string) rules.Rule {
		lookedUp = append(lookedUp, host)
		if rule, ok := selected[host]; ok {
			return rule
		}
		return rules.Rule{Decision: rules.Error, Payload: http.StatusUnavailableForLegalReasons}
	}}, config.SelectiveConfig{}, nil)
	if err != nil {
		t.Fatal(err)
	}

	h := proxyHandler.(*handler)
	t.Cleanup(func() { h.Close() })
	counts := make(map[*url.URL]int)
	h.createHandlerGroup = func(got *url.URL) handlerGroup {
		counts[got]++
		handlerWithStatus := func(status int) lifecycleHandler {
			return lifecycleHandler{
				serve: func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(status)
				},
			}
		}
		switch got {
		case nil:
			return handlerGroup{forwardHandler: handlerWithStatus(http.StatusCreated), connectHandler: handlerWithStatus(http.StatusAccepted)}
		case upstream:
			return handlerGroup{forwardHandler: handlerWithStatus(http.StatusNoContent), connectHandler: handlerWithStatus(http.StatusOK)}
		default:
			t.Errorf("unexpected upstream: %v", got)
			fallback := handlerWithStatus(http.StatusInternalServerError)
			return handlerGroup{forwardHandler: fallback, connectHandler: fallback}
		}
	}

	for _, tt := range []struct {
		name, method, target, hostname string
		proto, status                  int
	}{
		{"direct HTTP", "GET", "http://DIRECT.TEST.:80/", "direct.test", 1, 201},
		{"direct CONNECT", "CONNECT", "direct.test:443", "direct.test", 1, 202},
		{"upstream HTTP", "GET", "http://via.test/", "via.test", 1, 204},
		{"upstream CONNECT", "CONNECT", "via.test:443", "via.test", 1, 200},
		{"HTTP rejection", "GET", "http://blocked.test/", "blocked.test", 1, 429},
		{"invalid error payload", "GET", "http://broken.test/", "broken.test", 1, 500},
		{"default action for CONNECT", "CONNECT", "elsewhere.test:443", "elsewhere.test", 1, 451},
		{"origin form", "GET", "/resource", "", 1, 403},
		{"localhost", "GET", "http://LOCALHOST.:80/", "", 1, 403},
		{"loopback CONNECT", "CONNECT", "127.0.0.1:443", "", 1, 403},
		{"unsupported protocol before host filter", "GET", "http://localhost/", "", 2, 400},
	} {
		t.Run(tt.name, func(t *testing.T) {
			lookedUp = nil
			req := httptest.NewRequest(tt.method, tt.target, nil)
			req.ProtoMajor = tt.proto
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != tt.status {
				t.Errorf("status = %d, want %d", w.Code, tt.status)
			}
			if tt.hostname == "" {
				if len(lookedUp) != 0 {
					t.Errorf("selector called for a rejected request: %v", lookedUp)
				}
			} else if len(lookedUp) != 1 || lookedUp[0] != tt.hostname {
				t.Errorf("selector called with %v, want [%q]", lookedUp, tt.hostname)
			}
		})
	}
	if len(counts) != 2 || counts[nil] != 1 || counts[upstream] != 1 {
		t.Errorf("group creations = %v, want one direct and one upstream group", counts)
	}
}

type hijackRecorder struct {
	*httptest.ResponseRecorder
	conn net.Conn
}

func (w hijackRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.conn, bufio.NewReadWriter(bufio.NewReader(w.conn), bufio.NewWriter(w.conn)), nil
}

func TestHandlerResetsConnectionWithoutHTTPResponse(t *testing.T) {
	h, err := New(testSelector{selectFor: func(string) rules.Rule {
		return rules.Rule{Decision: rules.Reset}
	}}, config.SelectiveConfig{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })

	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	if err := client.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	w := hijackRecorder{ResponseRecorder: httptest.NewRecorder(), conn: server}
	w.Code = 0
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://reset.test/", nil))
	if w.Code != 0 {
		t.Errorf("RESET wrote HTTP status %d", w.Code)
	}
	if _, err := client.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Errorf("read after RESET = %v, want EOF", err)
	}
}
