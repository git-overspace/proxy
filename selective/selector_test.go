package selective

import (
	"maps"
	"net/http"
	"strings"
	"testing"
)

func TestSelectorDomainSuffix(t *testing.T) {
	s, err := newSelector(map[string]string{
		"*":                    "HTTP/404",
		"TEST":                 "HTTP/451",
		"WWW.Example.Test.":    "DIRECT",
		"api.example.test":     "HTTP/403",
		"xn--e1afmkfd.example": "RESET",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		host     string
		decision Decision
		status   int
	}{
		{host: "WWW.API.Example.TEST.:443", decision: Error, status: 403},
		{host: "x.y.api.example.test", decision: Error, status: 403},
		{host: "example.test", decision: Direct},
		{host: "mail.example.test", decision: Direct},
		{host: "notexample.test", decision: Error, status: 451},
		{host: "xn--e1afmkfd.example", decision: Reset},
		{host: "example.test.invalid", decision: Error, status: 404},
		{host: "192.0.2.1", decision: Error, status: 404},
	} {
		rule := s.SelectFor(tt.host)
		if rule.Decision != tt.decision || rule.Error() != tt.status {
			t.Errorf("SelectFor(%q) = %+v, want decision %v and status %d", tt.host, rule, tt.decision, tt.status)
		}
	}
}

func TestSelectorLongestNetwork(t *testing.T) {
	s, err := newSelector(map[string]string{
		"0.0.0.0/0":               "HTTP/400",
		"192.0.2.42/24":           "HTTP/403",
		"192.0.2.10/32":           "HTTP/404",
		"::ffff:198.51.100.0/120": "HTTP/410",
		"2001:db8::/32":           "HTTP/451",
		"2001:db8:0:1::/64":       "HTTP/429",
		"2001:db8:0:1::1/128":     "HTTP/503",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		host string
		code int
	}{
		{"203.0.113.1", 400},
		{"192.0.2.7", 403},
		{"192.0.2.10", 404},
		{"[::ffff:192.0.2.10]:443", 404},
		{"198.51.100.1", 410},
		{"2001:db8:1::1", 451},
		{"2001:db8:0:1::2", 429},
		{"2001:db8:0:1::1", 503},
	} {
		rule := s.SelectFor(tt.host)
		if rule.Decision != Error || rule.Error() != tt.code {
			t.Errorf("SelectFor(%q) = %+v, want HTTP/%d", tt.host, rule, tt.code)
		}
	}
	for _, host := range []string{"2001:db9::1", "example.test"} {
		if rule := s.SelectFor(host); rule.Decision != Direct {
			t.Errorf("SelectFor(%q) = %+v, want DIRECT", host, rule)
		}
	}
}

func TestSelectorRejectsInvalidRules(t *testing.T) {
	for _, tt := range []struct {
		name, key, value, diagnostic string
	}{
		{"empty key", "", "DIRECT", "must not be empty"},
		{"too many domain levels", "a.b.example.test", "DIRECT", "max 3"},
		{"domain with port", "service.example:443", "DIRECT", "invalid domain name"},
		{"wildcard", "*.example.test", "DIRECT", "invalid domain name"},
		{"empty label", "a..test", "DIRECT", "invalid domain name"},
		{"invalid prefix", "192.0.2.0/33", "DIRECT", "prefix"},
		{"short mapped prefix", "::ffff:192.0.2.0/95", "DIRECT", "at least /96"},
		{"unknown action", "192.0.2.0/24", "unrecognized-action", "unknown rule"},
		{"empty action", "192.0.2.0/24", "", "unknown rule"},
		{"status below range", "192.0.2.0/24", "HTTP/399", "400 to 599"},
		{"status above range", "192.0.2.0/24", "HTTP/600", "400 to 599"},
		{"invalid status", "192.0.2.0/24", "HTTP/no", "400 to 599"},
		{"missing proxy port", "192.0.2.0/24", "PROXY=proxy.test", "port must be set"},
		{"missing proxy address", "192.0.2.0/24", "PROXY=", "unknown rule"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newSelector(map[string]string{"*": "DIRECT", tt.key: tt.value})
			if err == nil || !strings.Contains(err.Error(), tt.diagnostic) {
				t.Fatalf("newSelector() error = %v, want %q", err, tt.diagnostic)
			}
			if tt.diagnostic == "unknown rule" && tt.value != "" && strings.Contains(err.Error(), tt.value) {
				t.Error("newSelector() error includes the original rule value")
			}
		})
	}
}

func TestSelectorRejectsEquivalentKeys(t *testing.T) {
	for _, tt := range []struct{ name, first, second string }{
		{"domain aliases", "WWW.Example.Test.", "example.test"},
		{"CIDR host bits", "192.0.2.1/24", "192.0.2.7/24"},
		{"IPv4-mapped prefix", "::ffff:192.0.2.42/120", "192.0.2.0/24"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newSelector(map[string]string{tt.first: "DIRECT", tt.second: "HTTP/403"})
			if err == nil || !strings.Contains(err.Error(), "key already exists") {
				t.Fatalf("newSelector() error = %v, want duplicate key error", err)
			}
		})
	}
}

func TestSelectorPreservesRuleMap(t *testing.T) {
	rules := map[string]string{"*": "HTTP/403", "example.test": "DIRECT"}
	want := maps.Clone(rules)
	for range 2 {
		s, err := newSelector(rules)
		if err != nil {
			t.Fatal(err)
		}
		if rule := s.SelectFor("unmatched.test"); rule.Decision != Error || rule.Error() != http.StatusForbidden {
			t.Errorf("default rule = %+v, want HTTP/403", rule)
		}
		if !maps.Equal(rules, want) {
			t.Errorf("newSelector() changed input rules: got %v, want %v", rules, want)
		}
	}

	rules["example.test"] = "INVALID"
	want = maps.Clone(rules)
	if _, err := newSelector(rules); err == nil {
		t.Error("newSelector() accepted an invalid rule")
	}
	if !maps.Equal(rules, want) {
		t.Errorf("newSelector() changed input rules after error: got %v, want %v", rules, want)
	}
}

func TestSelectorListsNormalizedUpstreams(t *testing.T) {
	s, err := newSelector(map[string]string{
		"*":               "PROXY=http://other.test:8080",
		"192.0.2.1/32":    "PROXY=Proxy.TEST:3128",
		"192.0.2.2/32":    "PROXY=http://proxy.test:3128/path?ignored=true",
		"2001:db8::1/128": "DIRECT",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"http://proxy.test:3128": true, "http://other.test:8080": true}
	for _, upstream := range s.Upstreams() {
		if address := upstream.String(); !want[address] {
			t.Errorf("unexpected or repeated upstream: %q", address)
		} else {
			delete(want, address)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing upstreams: %v", want)
	}
}
