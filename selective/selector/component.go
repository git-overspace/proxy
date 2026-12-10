package selector

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"git.overspace/proxy/selective/rules"
	"git.overspace/proxy/selective/utils"
)

type selector struct {
	defaultRule rules.Rule
	ruleMap     map[string]rules.Rule
	networks    map[netip.Prefix]string
	uCache      map[string]*url.URL
}

// New создает компонент с интерфейсом [Selector].
func New(ruleMap map[string]string) (Selector, error) {
	s := selector{
		ruleMap:  make(map[string]rules.Rule),
		networks: make(map[netip.Prefix]string),
		uCache:   make(map[string]*url.URL),
	}
	return &s, s.parseRules(ruleMap)
}

func (s *selector) parseRules(rules map[string]string) error {
	ok := false
	rule := "DIRECT"
	if _, ok = rules["*"]; ok {
		rule = rules["*"]
	}
	defaultRule, err := s.parseRule(rule)
	if err != nil {
		return fmt.Errorf("default rule: %w", err)
	}
	s.defaultRule = *defaultRule

	for key_, value := range rules {
		if key_ == "*" {
			continue
		}
		key, netPrefix, err := normalizeKey(key_)
		if err != nil {
			return fmt.Errorf("rule[%s]: %w", key_, err)
		}
		if _, found := s.ruleMap[key]; found {
			return fmt.Errorf("rule[%s]: key already exists", key_)
		}
		rule, err := s.parseRule(value)
		if err != nil {
			return fmt.Errorf("rule[%s]: %w", key_, err)
		}
		if netPrefix != nil {
			if _, found := s.networks[*netPrefix]; found {
				return fmt.Errorf("rule[%s]: net already exists", key_)
			}
			s.networks[*netPrefix] = key
		}
		s.ruleMap[key] = *rule
	}
	return nil
}

// SelectFor возвращает правило для заданного хоста, а при отсутствии совпадения — правило по умолчанию.
func (s *selector) SelectFor(host string) rules.Rule {
	var key string
	hostname := utils.NormalizeHostname(host)
	if addr, err := netip.ParseAddr(hostname); err == nil {
		addr = addr.Unmap()
		for bits := 0; bits <= addr.BitLen(); bits++ {
			prefix := netip.PrefixFrom(addr, bits).Masked()
			if matched, ok := s.networks[prefix]; ok {
				key = matched
			}
		}
		if rule, found := s.ruleMap[key]; found {
			return rule
		}
		return s.defaultRule
	}
	parts := strings.Split(strings.TrimPrefix(hostname, "www."), ".")
	parts = parts[max(0, len(parts)-3):]
	for i := range parts {
		key = strings.Join(parts[i:], ".")
		if rule, found := s.ruleMap[key]; found {
			return rule
		}
	}
	return s.defaultRule
}

// Upstreams возвращает список адресов вышестоящих прокси задействованных в правилах.
func (s *selector) Upstreams() []*url.URL {
	return slices.Collect(maps.Values(s.uCache))
}

// parseRule создает правило из конфигурационного значения.
func (s *selector) parseRule(value string) (*rules.Rule, error) {
	if value == "DIRECT" {
		return &rules.Rule{Decision: rules.Direct}, nil
	} else if value == "RESET" {
		return &rules.Rule{Decision: rules.Reset}, nil
	} else if code, ok := strings.CutPrefix(value, "HTTP/"); ok {
		code, err := strconv.Atoi(code)
		if err != nil || code < 400 || code > 599 {
			return nil, errors.New("HTTP/<code> rule requires a status from 400 to 599")
		}
		return &rules.Rule{Decision: rules.Error, Payload: code}, nil
	} else if address, ok := strings.CutPrefix(value, "PROXY="); ok {
		if address != "" {
			if u, err := utils.ValidateProxyURL(address); err == nil {
				if cu, ok := s.uCache[u.String()]; ok {
					return &rules.Rule{Decision: rules.Upstream, Payload: cu}, err
				}
				s.uCache[u.String()] = u
				return &rules.Rule{Decision: rules.Upstream, Payload: u}, err
			} else {
				return nil, fmt.Errorf("invalid proxy URL: %w", err)
			}
		}
	}
	return nil, fmt.Errorf("unknown rule")
}

// normalizeKey проверяет корректность ключа к карте правил.
func normalizeKey(key string) (string, *netip.Prefix, error) {
	if key == "" {
		return "", nil, fmt.Errorf("rule key must not be empty")
	}
	if strings.Contains(key, "/") {
		prefix, err := netip.ParsePrefix(key)
		if err != nil {
			return "", nil, fmt.Errorf("rule %q: %w", key, err)
		}
		if addr := prefix.Addr(); addr.Is4In6() {
			const mappedPrefixBits = 96
			if prefix.Bits() < mappedPrefixBits {
				return "", nil, fmt.Errorf("rule %q: IPv4-mapped prefix length must be at least /96", key)
			}
			prefix = netip.PrefixFrom(addr.Unmap(), prefix.Bits()-mappedPrefixBits)
		}
		prefix = prefix.Masked()
		return prefix.String(), &prefix, nil
	}
	hostname := strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(key), "."), "www.")
	if len(strings.Split(hostname, ".")) > 3 {
		return "", nil, fmt.Errorf("rule %q: too many domain levels (max 3)", key)
	}
	if err := utils.ValidateDomainName(hostname); err != nil {
		return "", nil, fmt.Errorf("rule %q: %w", key, err)
	}
	return hostname, nil, nil
}
