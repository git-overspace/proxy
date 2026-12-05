package proxy

import "testing"

func TestValidateProxyURL(t *testing.T) {
	for _, tt := range []struct {
		input, want string
	}{
		{input: "proxy.test:3128", want: "//proxy.test:3128"},
		{input: "//PROXY.TEST:3128", want: "//proxy.test:3128"},
		{input: "HTTP://User:Pass@PROXY.TEST:3128/path?q=value#fragment", want: "http://User:Pass@proxy.test:3128"},
		{input: "http://[::1]:3128", want: "http://[::1]:3128"},
		{input: "socks5://proxy.test:1080", want: "socks5://proxy.test:1080"},
		{input: "proxy.test:0", want: "//proxy.test:0"},
		{input: "proxy.test:65535", want: "//proxy.test:65535"},
	} {
		t.Run(tt.input, func(t *testing.T) {
			got, err := ValidateProxyURL(tt.input)
			if err != nil || got.String() != tt.want {
				t.Fatalf("ValidateProxyURL(%q) = %v, %v; want %s", tt.input, got, err, tt.want)
			}
		})
	}
}

func TestValidateProxyURLRejectsInvalidAddress(t *testing.T) {
	for _, input := range []string{"", "http://:3128", "proxy.test", "proxy.test:", "proxy.test:65536", "proxy.test:-1", "proxy.test:port", "http://[::1", "http://user%zz@proxy.test:3128", "http://::1:3128"} {
		t.Run(input, func(t *testing.T) {
			got, err := ValidateProxyURL(input)
			if err == nil || got != nil {
				t.Fatalf("ValidateProxyURL(%q) = %v, %v; want error", input, got, err)
			}
		})
	}
}

func TestNormalizeHostname(t *testing.T) {
	for _, tt := range []struct{ input, want string }{
		{"EXAMPLE.TEST.:80", "example.test"}, {"Example.Test.", "example.test"},
		{"[::1]:443", "::1"}, {"::1", "::1"}, {"", ""},
	} {
		if got := NormalizeHostname(tt.input); got != tt.want {
			t.Errorf("NormalizeHostname(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestIsLocalHost(t *testing.T) {
	for _, tt := range []struct {
		host string
		want bool
	}{
		{"", true}, {"LOCALHOST.:80", true}, {"127.1.2.3", true},
		{"[::1]:443", true}, {"::ffff:127.0.0.1", true}, {"0.0.0.0", true}, {"::", true},
		{"example.test", false}, {"localhost.example.test", false},
		{"192.168.1.1", false}, {"192.0.2.1", false}, {"2001:db8::1", false},
	} {
		if got := IsLocalHost(tt.host); got != tt.want {
			t.Errorf("IsLocalHost(%q) = %t, want %t", tt.host, got, tt.want)
		}
	}
}

func TestHasAllowedTLD(t *testing.T) {
	for _, tt := range []struct {
		host string
		want bool
	}{
		{"EXAMPLE.TEST.:80", true}, {"sub.example.test", true}, {"example.org", true},
		{"test", false}, {"example.test.invalid", false}, {"example.notest", false}, {"", false},
	} {
		if got := HasAllowedTLD(tt.host, []string{"test", "org"}); got != tt.want {
			t.Errorf("HasAllowedTLD(%q) = %t, want %t", tt.host, got, tt.want)
		}
	}
	if HasAllowedTLD("example.test", nil) {
		t.Fatal("empty allowlist accepted a host")
	}
}
