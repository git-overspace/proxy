package selective

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"git.overspace/proxy/internal/utils"
)

// Selector интерфейс выбора подходящего правила обработки запроса.
type Selector interface {
	// SelectFor возвращает правило для заданного хоста, а при отсутствии совпадения — правило по умолчанию.
	SelectFor(host string) Rule
	// Upstreams возвращает список адресов вышестоящих прокси задействованных в правилах.
	Upstreams() []*url.URL
}

// SelectorFactory фабрика создающая/возвращающая компонент с интерфейсом [Selector].
type SelectorFactory func(rules map[string]string) (Selector, error)

type selector struct {
	defaultRule Rule
	ruleMap     map[string]Rule
	networks    map[netip.Prefix]string
	uCache      map[string]*url.URL
}

// newSelector создает компонент с интерфейсом [Selector].
func newSelector(rules map[string]string) (Selector, error) {
	s := selector{
		ruleMap:  make(map[string]Rule),
		networks: make(map[netip.Prefix]string),
		uCache:   make(map[string]*url.URL),
	}
	return &s, s.parseRules(rules)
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
func (s *selector) SelectFor(host string) Rule {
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
func (s *selector) parseRule(value string) (*Rule, error) {
	if value == "DIRECT" {
		return &Rule{Decision: Direct}, nil
	} else if value == "RESET" {
		return &Rule{Decision: Reset}, nil
	} else if code, ok := strings.CutPrefix(value, "HTTP/"); ok {
		code, err := strconv.Atoi(code)
		if err != nil || code < 400 || code > 599 {
			return nil, errors.New("HTTP/<code> rule requires a status from 400 to 599")
		}
		return &Rule{Decision: Error, Payload: code}, nil
	} else if address, ok := strings.CutPrefix(value, "PROXY="); ok {
		if address != "" {
			if u, err := utils.ValidateProxyURL(address); err == nil {
				if u.Scheme == "" {
					u.Scheme = "http"
				}
				if cu, ok := s.uCache[u.String()]; ok {
					return &Rule{Decision: Upstream, Payload: cu}, err
				}
				s.uCache[u.String()] = u
				return &Rule{Decision: Upstream, Payload: u}, err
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
