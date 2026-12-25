package selector_test

import (
	"strings"
	"testing"

	"git.overspace/proxy/selective/rules"
	"git.overspace/proxy/selective/selector"
)

func newSelector(t *testing.T, entries map[string]string) rules.Selector {
	t.Helper()
	s, err := selector.New(entries)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSelectorDomainSuffix(t *testing.T) {
	s := newSelector(t, map[string]string{
		"TEST":                 "HTTP/451",
		"WWW.Example.Test.":    "DIRECT",
		"api.example.test":     "HTTP/403",
		"www.www.test":         "HTTP/429",
		"xn--e1afmkfd.example": "RESET",
	})
	for _, tt := range []struct {
		host     string
		decision rules.Decision
		status   int
	}{
		{host: "WWW.API.Example.TEST.:443", decision: rules.Error, status: 403},
		{host: "x.y.api.example.test", decision: rules.Error, status: 403},
		{host: "www.test", decision: rules.Error, status: 429},
		{host: "x.www.www.test", decision: rules.Error, status: 429},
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
	s := newSelector(t, nil)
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
	if err := s.SetRules(t.Context(), []rules.Entry{
		{Key: "example.test", Value: "HTTP/403"},
		{Key: "198.51.100.0/24", Value: "HTTP/429"},
	}); err != nil {
		t.Fatal(err)
	}
	assertDefault(rules.Direct, 0)
	if err := s.SetRule(t.Context(), "*", "HTTP/451"); err != nil {
		t.Fatal(err)
	}
	assertDefault(rules.Error, 451)
	for host, want := range map[string]int{"example.test": 403, "198.51.100.1": 429} {
		rule := s.SelectFor(host)
		if rule.Decision != rules.Error || rule.Error() != want {
			t.Errorf("SelectFor(%q) = %+v, want explicit rule HTTP/%d", host, rule, want)
		}
	}
	if err := s.DelRule(t.Context(), "*"); err != nil {
		t.Fatal(err)
	}
	assertDefault(rules.Direct, 0)
}

func TestSelectorRejectsInvalidRules(t *testing.T) {
	for _, tt := range []struct{ name, key, value string }{
		{"empty key", "", "DIRECT"},
		{"domain with port", "service.example:443", "DIRECT"},
		{"wildcard domain", "*.example.test", "DIRECT"},
		{"default key with prefix", "www.*", "DIRECT"},
		{"default key with trailing dot", "*.", "DIRECT"},
		{"empty label", "a..test", "DIRECT"},
		{"IPv4 without CIDR", "192.0.2.1", "DIRECT"},
		{"IPv4 with trailing dot without CIDR", "192.0.2.1.", "DIRECT"},
		{"IPv6 without CIDR", "2001:db8::1", "DIRECT"},
		{"IPv6 with trailing dot without CIDR", "2001:db8::1.", "DIRECT"},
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
			err := s.SetRule(t.Context(), tt.key, tt.value)
			if err == nil {
				t.Fatal("SetRule() accepted an invalid rule")
			}
			if tt.value != "" && strings.Contains(err.Error(), tt.value) {
				t.Error("SetRule() error exposes the raw rule value")
			}
		})
	}
}

func TestNewRejectsEquivalentKeys(t *testing.T) {
	for _, tt := range []struct{ name, first, second string }{
		{"domain aliases", "WWW.Example.Test.", "example.test"},
		{"trimmed domain aliases", "www.www.example.test", "example.test"},
		{"CIDR host bits", "192.0.2.1/24", "192.0.2.7/24"},
		{"IPv4-mapped prefix", "::ffff:192.0.2.42/120", "192.0.2.0/24"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := selector.New(map[string]string{tt.first: "DIRECT", tt.second: "HTTP/403"}); err == nil {
				t.Fatalf("New() accepted equivalent keys %q and %q", tt.first, tt.second)
			}
		})
	}
}

func TestSelectorSetRuleReplacesExistingRule(t *testing.T) {
	for _, tt := range []struct{ name, key, alias, host string }{
		{"same key", "example.test", "example.test", "example.test"},
		{"domain alias", "WWW.Example.Test.", "example.test", "www.example.test"},
		{"CIDR alias", "192.0.2.1/24", "::ffff:192.0.2.42/120", "192.0.2.42"},
		{"default", "*", "*", "unmatched.test"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newSelector(t, map[string]string{tt.key: "HTTP/451"})
			if err := s.SetRule(t.Context(), tt.alias, "HTTP/403"); err != nil {
				t.Fatal(err)
			}
			if err := s.SetRule(t.Context(), tt.alias, "HTTP/399"); err == nil {
				t.Fatal("SetRule() accepted an invalid replacement")
			}
			if got := s.SelectFor(tt.host); got.Error() != 403 {
				t.Errorf("SelectFor(%q) = %+v, want HTTP/403", tt.host, got)
			}
		})
	}
}

func TestSelectorHasRuleChecksOnlyTheNormalizedKey(t *testing.T) {
	s := newSelector(t, map[string]string{"example.test": "DIRECT", "192.0.2.0/24": "DIRECT"})
	for _, tt := range []struct {
		key  string
		want bool
	}{
		{key: "WWW.Example.Test.", want: true},
		{key: "::ffff:192.0.2.42/120", want: true},
		{key: "sub.example.test"},
		{key: "192.0.2.42/32"},
		{key: "*"},
		{key: "www.*"},
	} {
		if got := s.HasRule(tt.key); got != tt.want {
			t.Errorf("HasRule(%q) = %t, want %t", tt.key, got, tt.want)
		}
	}
	if err := s.SetRule(t.Context(), "*", "DIRECT"); err != nil {
		t.Fatal(err)
	}
	if !s.HasRule("*") {
		t.Error("HasRule(*) did not find an explicitly set rule")
	}
}

func TestSelectorDelRule(t *testing.T) {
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
			if err := s.DelRule(t.Context(), tt.alias); err != nil {
				t.Fatal(err)
			}
			if s.HasRule(tt.key) {
				t.Errorf("HasRule(%q) found a deleted rule", tt.key)
			}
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

func TestSelectorNormalizesRuleValueWithoutChangingRules(t *testing.T) {
	s := newSelector(t, map[string]string{"example.test": "HTTP/451"})
	for _, tt := range []struct{ input, want string }{
		{"DIRECT", "DIRECT"},
		{"RESET", "RESET"},
		{"HTTP/0451", "HTTP/451"},
		{"PROXY=Upstream.TEST:3128", "PROXY=http://upstream.test:3128"},
	} {
		if got, err := s.Normalize(tt.input); err != nil || got != tt.want {
			t.Errorf("Normalize(%q) = %q, %v; want %q, nil", tt.input, got, err, tt.want)
		}
	}
	for _, input := range []string{"", "HTTP/200", "PROXY=upstream.test"} {
		if got, err := s.Normalize(input); err == nil || got != "" {
			t.Errorf("Normalize(%q) = %q, %v; want empty string and an error", input, got, err)
		}
	}
	if got := s.Rules(); len(got) != 1 || got["example.test"] != "HTTP/451" {
		t.Errorf("Normalize changed the selector: %v", got)
	}
}
