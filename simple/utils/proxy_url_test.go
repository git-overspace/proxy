package utils

import "testing"

func TestValidateProxyURL(t *testing.T) {
	for _, tt := range []struct {
		input, want string
	}{
		{input: "proxy.test:3128", want: "http://proxy.test:3128"},
		{input: "//PROXY.TEST:3128", want: "http://proxy.test:3128"},
		{input: "HTTP://User:Pass@PROXY.TEST:3128/path?q=value#fragment", want: "http://User:Pass@proxy.test:3128"},
		{input: "http://[::1]:3128", want: "http://[::1]:3128"},
		{input: "HTTPS://proxy.test:8443", want: "https://proxy.test:8443"},
		{input: "socks5://proxy.test:1080", want: "socks5://proxy.test:1080"},
		{input: "SOCKS5H://proxy.test:1080", want: "socks5h://proxy.test:1080"},
		{input: "proxy.test:0", want: "http://proxy.test:0"},
		{input: "proxy.test:65535", want: "http://proxy.test:65535"},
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
	for _, input := range []string{"", "http://:3128", "proxy.test", "proxy.test:", "proxy.test:65536", "proxy.test:-1", "proxy.test:port", "http://[::1", "http://user%zz@proxy.test:3128", "http://::1:3128", "socks4://proxy.test:1080"} {
		t.Run(input, func(t *testing.T) {
			got, err := ValidateProxyURL(input)
			if err == nil || got != nil {
				t.Fatalf("ValidateProxyURL(%q) = %v, %v; want error", input, got, err)
			}
		})
	}
}
