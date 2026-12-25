package rules_test

import (
	"strings"
	"testing"

	"git.overspace/proxy/selective/rules"
)

func TestKeyRoundTrip(t *testing.T) {
	for _, tt := range []struct{ input, canonical string }{
		{"*", "*"},
		{"WWW.Example.TEST.", "example.test"},
		{"www.www.example.test", "example.test"},
		{"www.www.test", "www.test"},
		{"www.test", "www.test"},
		{"a.b.example.test", "b.example.test"},
		{"api.www.example.test", "example.test"},
		{"192.0.2.42/24", "192.0.2.0/24"},
		{"192.0.2.1/32", "192.0.2.1/32"},
		{"::ffff:192.0.2.42/120", "192.0.2.0/24"},
		{"2001:0DB8:0:0::1234/64", "2001:db8::/64"},
		{"2001:db8::1/128", "2001:db8::1/128"},
	} {
		t.Run(tt.input, func(t *testing.T) {
			key, err := rules.ParseKey(tt.input)
			if err != nil {
				t.Fatal(err)
			}
			canonical := key.String()
			if canonical != tt.canonical {
				t.Fatalf("canonical key = %q, want %q", canonical, tt.canonical)
			}
			reparsed, err := rules.ParseKey(canonical)
			if err != nil || reparsed != key {
				t.Fatalf("reparsed key = %+v, error = %v; want %+v", reparsed, err, key)
			}
		})
	}
}

func TestKeyRejectsIPWithoutCIDR(t *testing.T) {
	for _, input := range []string{"192.0.2.1", "192.0.2.1.", "2001:db8::1", "2001:db8::1."} {
		t.Run(input, func(t *testing.T) {
			_, err := rules.ParseKey(input)
			if err == nil || !strings.Contains(err.Error(), "IP rule key requires a CIDR prefix") {
				t.Fatalf("ParseKey(%q) error = %v, want an IP CIDR prefix error", input, err)
			}
		})
	}
}

func TestValueRoundTrip(t *testing.T) {
	for _, tt := range []struct {
		input, canonical string
		decision         rules.Decision
	}{
		{"DIRECT", "DIRECT", rules.Direct},
		{"RESET", "RESET", rules.Reset},
		{"HTTP/0451", "HTTP/451", rules.Error},
		{"PROXY=Upstream.TEST:3128", "PROXY=http://upstream.test:3128", rules.Upstream},
		{
			"PROXY=socks5h://user:pass%40word@UPSTREAM.TEST:1080/path",
			"PROXY=socks5h://user:pass%40word@upstream.test:1080",
			rules.Upstream,
		},
	} {
		t.Run(tt.input, func(t *testing.T) {
			rule, err := rules.ParseValue(tt.input)
			if err != nil || rule.Decision != tt.decision {
				t.Fatalf("parsed decision = %v, error = %v; want %v", rule.Decision, err, tt.decision)
			}
			canonical := rules.FormatValue(rule)
			if canonical != tt.canonical {
				t.Fatalf("canonical value = %q, want %q", canonical, tt.canonical)
			}
			reparsed, err := rules.ParseValue(canonical)
			if err != nil || reparsed.Decision != rule.Decision || rules.FormatValue(reparsed) != canonical {
				t.Fatalf("value %q did not round-trip: %+v, error = %v", canonical, reparsed, err)
			}
		})
	}
}
