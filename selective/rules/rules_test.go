package rules_test

import (
	"net/http"
	"net/url"
	"testing"

	"git.overspace/proxy/selective/rules"
)

func TestRulePayload(t *testing.T) {
	upstream := &url.URL{Scheme: "http", Host: "proxy.test:3128"}
	for _, tt := range []struct {
		name     string
		rule     rules.Rule
		status   int
		upstream *url.URL
	}{
		{name: "reset", rule: rules.Rule{}},
		{name: "direct", rule: rules.Rule{Decision: rules.Direct}},
		{name: "direct with HTTP status", rule: rules.Rule{Decision: rules.Direct, Payload: http.StatusForbidden}},
		{name: "direct with upstream URL", rule: rules.Rule{Decision: rules.Direct, Payload: upstream}},
		{name: "error with upstream URL", rule: rules.Rule{Decision: rules.Error, Payload: upstream}},
		{name: "upstream with HTTP status", rule: rules.Rule{Decision: rules.Upstream, Payload: http.StatusForbidden}},
		{
			name:   "HTTP error",
			rule:   rules.Rule{Decision: rules.Error, Payload: http.StatusForbidden},
			status: http.StatusForbidden,
		},
		{
			name:     "upstream",
			rule:     rules.Rule{Decision: rules.Upstream, Payload: upstream},
			upstream: upstream,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.rule.Error(); got != tt.status {
				t.Errorf("Error() = %d, want %d", got, tt.status)
			}
			if got := tt.rule.Upstream(); got != tt.upstream {
				t.Errorf("Upstream() = %p, want %p", got, tt.upstream)
			}
		})
	}
}
