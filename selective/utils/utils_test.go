package utils

import (
	"strings"
	"testing"
)

func TestValidateDomainName(t *testing.T) {
	label := strings.Repeat("a", 63)
	nameAtLimit := label + "." + label + "." + label + "." + strings.Repeat("b", 61)
	for _, tt := range []struct {
		name, host string
		valid      bool
	}{
		{"single label", "test", true},
		{"hyphen and digits", "api-2.example.test", true},
		{"Punycode", "xn--e1afmkfd.test", true},
		{"maximum label length", label + ".test", true},
		{"maximum name length", nameAtLimit, true},
		{"empty name", "", false},
		{"empty label", "api..test", false},
		{"trailing dot", "example.test.", false},
		{"leading hyphen", "-api.test", false},
		{"trailing hyphen", "api-.test", false},
		{"uppercase", "Example.test", false},
		{"underscore", "api_v2.test", false},
		{"non-ASCII", "münchen.test", false},
		{"label too long", label + "a.test", false},
		{"name too long", nameAtLimit + "b", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateDomainName(tt.host); (err == nil) != tt.valid {
				t.Errorf("ValidateDomainName(%q) = %v, want valid = %t", tt.host, err, tt.valid)
			}
		})
	}
}
