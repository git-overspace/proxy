package selector_test

import (
	"strings"
	"testing"

	"git.overspace/proxy/selective/rules"
	"git.overspace/proxy/selective/selector"
)

func newSelector(t *testing.T, entries map[string]string) rules.Selector {
	t.Helper()
	s, err := selector.New()
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range entries {
		if err := s.AddRule(key, value); err != nil {
			t.Fatalf("AddRule(%q, %q): %v", key, value, err)
		}
	}
	return s
}

func TestSelectorDomainSuffix(t *testing.T) {
	s := newSelector(t, map[string]string{
		"TEST":                 "HTTP/451",
		"WWW.Example.Test.":    "DIRECT",
		"api.example.test":     "HTTP/403",
		"xn--e1afmkfd.example": "RESET",
	})
	for _, tt := range []struct {
		host     string
		decision rules.Decision
		status   int
	}{
		{host: "WWW.API.Example.TEST.:443", decision: rules.Error, status: 403},
		{host: "x.y.api.example.test", decision: rules.Error, status: 403},
		{host: "mail.example.test", decision: rules.Direct},
		{host: "notexample.test", decision: rules.Error, status: 451},
		{host: "xn--e1afmkfd.example", decision: rules.Reset},
		{host: "example.test.invalid", decision: rules.Direct},
	} {
		rule := s.SelectFor(tt.host)
		if rule.Decision != tt.decision || rule.Error() != tt.status {
			t.Errorf("SelectFor(%q) = %+v, want decision %v and status %d", tt.host, rule, tt.decision, tt.status)
		}
	}
}

func TestSelectorLongestNetwork(t *testing.T) {
	s := newSelector(t, map[string]string{
		"0.0.0.0/0":               "HTTP/400",
		"192.0.2.42/24":           "HTTP/403",
		"192.0.2.10/32":           "HTTP/404",
		"::ffff:198.51.100.0/120": "HTTP/410",
		"2001:db8::/32":           "HTTP/451",
		"2001:db8:0:1::/64":       "HTTP/429",
		"2001:db8:0:1::1/128":     "HTTP/503",
	})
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
		if rule.Decision != rules.Error || rule.Error() != tt.code {
			t.Errorf("SelectFor(%q) = %+v, want HTTP/%d", tt.host, rule, tt.code)
		}
	}
}

func TestSelectorDefaultRule(t *testing.T) {
	s := newSelector(t, map[string]string{
		"example.test":    "HTTP/403",
		"198.51.100.0/24": "HTTP/429",
	})
	assertDefault := func(decision rules.Decision, status int) {
		t.Helper()
		for _, host := range []string{"unmatched.test", "192.0.2.1"} {
			rule := s.SelectFor(host)
			if rule.Decision != decision || rule.Error() != status {
				t.Errorf("SelectFor(%q) = %+v, want decision %v and status %d", host, rule, decision, status)
			}
		}
	}
	assertDefault(rules.Direct, 0)
	if err := s.AddRule("*", "HTTP/451"); err != nil {
		t.Fatal(err)
	}
	assertDefault(rules.Error, 451)
	for host, want := range map[string]int{"example.test": 403, "198.51.100.1": 429} {
		rule := s.SelectFor(host)
		if rule.Decision != rules.Error || rule.Error() != want {
			t.Errorf("SelectFor(%q) = %+v, want explicit rule HTTP/%d", host, rule, want)
		}
	}
	s.RemoveRule("*")
	assertDefault(rules.Direct, 0)
}

func TestSelectorRejectsInvalidRules(t *testing.T) {
	for _, tt := range []struct{ name, key, value string }{
		{"empty key", "", "DIRECT"},
		{"too many domain levels", "a.b.example.test", "DIRECT"},
		{"domain with port", "service.example:443", "DIRECT"},
		{"wildcard domain", "*.example.test", "DIRECT"},
		{"empty label", "a..test", "DIRECT"},
		{"invalid prefix", "192.0.2.0/33", "DIRECT"},
		{"short mapped prefix", "::ffff:192.0.2.0/95", "DIRECT"},
		{"unknown action", "example.test", "unrecognized-action"},
		{"empty action", "example.test", ""},
		{"status below range", "example.test", "HTTP/399"},
		{"status above range", "example.test", "HTTP/600"},
		{"invalid status", "example.test", "HTTP/no"},
		{"missing proxy port", "example.test", "PROXY=proxy.test"},
		{"missing proxy address", "example.test", "PROXY="},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newSelector(t, nil)
			err := s.AddRule(tt.key, tt.value)
			if err == nil {
				t.Fatal("AddRule() accepted an invalid rule")
			}
			if tt.value != "" && strings.Contains(err.Error(), tt.value) {
				t.Error("AddRule() error exposes the raw rule value")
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
			s := newSelector(t, map[string]string{tt.first: "DIRECT"})
			if err := s.AddRule(tt.second, "HTTP/403"); err == nil {
				t.Fatalf("AddRule() accepted %q after equivalent key %q", tt.second, tt.first)
			}
		})
	}
}

func TestSelectorRemoveRule(t *testing.T) {
	for _, tt := range []struct{ name, key, alias, host string }{
		{"domain", "example.test", "WWW.Example.Test.", "www.example.test"},
		{"CIDR", "192.0.2.0/24", "::ffff:192.0.2.42/120", "192.0.2.42"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newSelector(t, map[string]string{tt.key: "HTTP/403"})
			before := s.SelectFor(tt.host)
			if before.Decision != rules.Error || before.Error() != 403 {
				t.Errorf("SelectFor(%q) before removal = %+v, want HTTP/403", tt.host, before)
			}
			s.RemoveRule(tt.alias)
			if after := s.SelectFor(tt.host); after.Decision != rules.Direct {
				t.Errorf("SelectFor(%q) after removal = %+v, want DIRECT", tt.host, after)
			}
		})
	}
}

func TestSelectorReusesNormalizedUpstream(t *testing.T) {
	s := newSelector(t, map[string]string{
		"one.test": "PROXY=Proxy.TEST:3128",
		"two.test": "PROXY=http://proxy.test:3128/path?ignored=true",
	})
	first := s.SelectFor("one.test")
	second := s.SelectFor("two.test")
	upstream := first.Upstream()
	if first.Decision != rules.Upstream || upstream == nil || upstream.String() != "http://proxy.test:3128" {
		t.Fatalf("first rule = %+v, want normalized upstream http://proxy.test:3128", first)
	}
	if second.Decision != rules.Upstream || second.Upstream() != upstream {
		t.Errorf("second rule = %+v, want the same normalized URL as the first rule", second)
	}
}
