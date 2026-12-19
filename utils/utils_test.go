package utils_test

import (
	"strings"
	"testing"

	"git.overspace/proxy/utils"
)

func TestValidateProxyURL(t *testing.T) {
	for _, tt := range []struct {
		input, want string
	}{
		{input: "Proxy.Example:3128", want: "http://proxy.example:3128"},
		{input: "socks5h://user:pass@[2001:DB8::1]:1080/ignored?x=1#fragment", want: "socks5h://user:pass@[2001:db8::1]:1080"},
		{input: "https://proxy.example:8443", want: "https://proxy.example:8443"},
		{input: "ftp://proxy.example:21"},
		{input: "proxy.example"},
		{input: "proxy.example:65536"},
		{input: "http://:3128"},
		{input: "%invalid"},
	} {
		t.Run(tt.input, func(t *testing.T) {
			got, err := utils.ValidateProxyURL(tt.input)
			if tt.want == "" {
				if err == nil || got != nil {
					t.Fatalf("ValidateProxyURL(%q) = %v, %v; want an error", tt.input, got, err)
				}
				return
			}
			if err != nil || got == nil || got.String() != tt.want {
				t.Fatalf("ValidateProxyURL(%q) = %v, %v; want %q", tt.input, got, err, tt.want)
			}
		})
	}
}

func TestSystemProxy(t *testing.T) {
	const fallback = "proxy.example:3128"
	t.Setenv("HTTP_PROXY", "https://proxy.example:8443")
	t.Setenv("http_proxy", fallback)
	if got := utils.SystemProxy(); got == nil || got.String() != "https://proxy.example:8443" {
		t.Errorf("SystemProxy() with both variables = %v, want HTTP_PROXY", got)
	}

	t.Setenv("HTTP_PROXY", "")
	if got := utils.SystemProxy(); got == nil || got.String() != "http://"+fallback {
		t.Errorf("SystemProxy() with lowercase variable = %v, want http_proxy", got)
	}

	t.Setenv("HTTP_PROXY", "invalid")
	if got := utils.SystemProxy(); got != nil {
		t.Errorf("SystemProxy() with invalid HTTP_PROXY = %v, want nil", got)
	}
}

func TestIsLocalHost(t *testing.T) {
	for _, tt := range []struct {
		host string
		want bool
	}{
		{host: "", want: true},
		{host: "LOCALHOST.:8080", want: true},
		{host: "127.1.2.3", want: true},
		{host: "[::1]:443", want: true},
		{host: "::ffff:127.0.0.1", want: true},
		{host: "0.0.0.0", want: true},
		{host: "::", want: true},
		{host: "api.example.test"},
		{host: "192.0.2.1"},
	} {
		if got := utils.IsLocalHost(tt.host); got != tt.want {
			t.Errorf("IsLocalHost(%q) = %t, want %t", tt.host, got, tt.want)
		}
	}
}

func TestValidateDomainName(t *testing.T) {
	label := strings.Repeat("a", 63)
	for _, tt := range []struct {
		name, domain string
		valid        bool
	}{
		{"ASCII", "api-2.example.test", true},
		{"Punycode", "xn--e1afmkfd.example", true},
		{"maximum length", strings.Repeat(label+".", 3) + label[:61], true},
		{"empty name", "", false},
		{"empty label", "example..test", false},
		{"label too long", label + "a.test", false},
		{"name too long", strings.Repeat(label+".", 3) + label[:62], false},
		{"leading hyphen", "-example.test", false},
		{"trailing hyphen", "example-.test", false},
		{"not normalized", "Example.test.", false},
		{"Unicode label", "пример.test", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := utils.ValidateDomainName(tt.domain); (err == nil) != tt.valid {
				t.Errorf("ValidateDomainName(%q) = %v, want valid: %t", tt.domain, err, tt.valid)
			}
		})
	}
}
