package rules

import "testing"

func TestSelectDomain(t *testing.T) {
	for _, tt := range []struct {
		name, host, want string
		keys             []string
	}{
		{name: "empty rules", host: "www.aa.500.xx.com"},
		{name: "missing TLD", host: "www.aa.500.xx.com", keys: []string{"xx.com", "500.xx.com"}},
		{name: "missing second level", host: "www.aa.500.xx.com", keys: []string{"com", "500.xx.com"}, want: "com"},
		{name: "missing third level", host: "www.aa.500.xx.com", keys: []string{"com", "xx.com"}, want: "xx.com"},
		{name: "third level", host: "www.aa.500.xx.com", keys: []string{"com", "xx.com", "500.xx.com"}, want: "500.xx.com"},
		{name: "ignore full name", host: "aa.500.xx.com", keys: []string{"com", "xx.com", "500.xx.com", "aa.500.xx.com"}, want: "500.xx.com"},
		{name: "strip www", host: "www.xx.com", keys: []string{"com", "xx.com", "www.xx.com"}, want: "xx.com"},
		{name: "two labels", host: "xx.com", keys: []string{"com", "xx.com"}, want: "xx.com"},
		{name: "single label", host: "com", keys: []string{"com"}, want: "com"},
		{name: "label boundary", host: "notcom", keys: []string{"com"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, err := New(tt.keys)
			if err != nil {
				t.Fatal(err)
			}
			key, ok := s.Select(tt.host)
			if key != tt.want || ok != (tt.want != "") {
				t.Fatalf("Select(%q) = %q, %t; want %q", tt.host, key, ok, tt.want)
			}
		})
	}
}

func TestSelectNetwork(t *testing.T) {
	s, err := New([]string{
		"0.0.0.0/0", "192.0.2.0/24", "192.0.2.128/25", "192.0.2.200/32",
		"::/0", "2001:db8::1/32", "2001:db8:1::/48", "2001:db8:1::7/128",
	})
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]string{
		"198.51.100.1":       "0.0.0.0/0",
		"192.0.2.1":          "192.0.2.0/24",
		"192.0.2.129":        "192.0.2.128/25",
		"192.0.2.200":        "192.0.2.200/32",
		"::ffff:192.0.2.129": "192.0.2.128/25",
		"2001:db9::1":        "::/0",
		"2001:db8:2::1":      "2001:db8::1/32",
		"2001:db8:1::1":      "2001:db8:1::/48",
		"2001:db8:1::7":      "2001:db8:1::7/128",
	} {
		t.Run(host, func(t *testing.T) {
			if key, ok := s.Select(host); !ok || key != want {
				t.Fatalf("Select(%q) = %q, %t; want %q", host, key, ok, want)
			}
		})
	}
	withoutParent, err := New([]string{"192.0.2.0/24"})
	if err != nil {
		t.Fatal(err)
	}
	if key, ok := withoutParent.Select("192.0.2.1"); !ok || key != "192.0.2.0/24" {
		t.Fatalf("network without parent = %q, %t", key, ok)
	}
	for _, host := range []string{"198.51.100.1", "2001:db8::1", "example.test"} {
		if key, ok := withoutParent.Select(host); ok || key != "" {
			t.Errorf("Select(%q) = %q, %t; want no match", host, key, ok)
		}
	}
}

func TestNewRejectsInvalidRules(t *testing.T) {
	for _, keys := range [][]string{
		{""}, {"192.0.2.0/33"}, {"2001:db8::/129"}, {"not-a-network/24"},
		{"192.0.2.1/24", "192.0.2.0/24"},
	} {
		if s, err := New(keys); err == nil || s != nil {
			t.Errorf("New(%q) = %v, %v; want error", keys, s, err)
		}
	}
}
