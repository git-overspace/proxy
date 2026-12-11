package selector

import (
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"sync"

	"git.overspace/proxy/selective/rules"
	"git.overspace/proxy/selective/utils"
)

type component struct {
	anyMap sync.Map
}

// New создает компонент с интерфейсом [rules.Selector].
func New() (rules.Selector, error) {
	return &component{}, nil
}

// AddRule формирует правило из строкового пары (ключ, значение) и добавляет в селектор.
func (c *component) AddRule(key, value string) error {
	nKey, netPrefix, err := normalizeKey(key)
	if err != nil {
		return fmt.Errorf("wrong rule key: %s", key)
	}
	rule, err := c.parseRule(value)
	if err != nil {
		return fmt.Errorf("rule[%s] wrong", key)
	}

	if netPrefix != nil {
		if _, exist := c.anyMap.LoadOrStore(*netPrefix, *rule); exist {
			return fmt.Errorf("rule[%s] already exist", key)
		}

	} else {
		if _, exist := c.anyMap.LoadOrStore(nKey, *rule); exist {
			return fmt.Errorf("rule[%s] already exist", key)
		}
	}
	return nil
}

// RemoveRule удаляет правило из селектора по его ключу
func (c *component) RemoveRule(key string) {
	nKey, netPrefix, err := normalizeKey(key)
	if err == nil {
		if netPrefix != nil {
			c.anyMap.Delete(*netPrefix)
		} else {
			c.anyMap.Delete(nKey)
		}
	}
}

func (c *component) defaultRule() rules.Rule {
	if value, found := c.anyMap.Load("*"); found {
		if rule, ok := value.(rules.Rule); ok {
			return rule
		}
	}
	return rules.Rule{Decision: rules.Direct}
}

// SelectFor implements [rules.Selector].
func (c *component) SelectFor(host string) rules.Rule {
	var key string
	hostname := utils.NormalizeHostname(host)
	if addr, err := netip.ParseAddr(hostname); err == nil {
		addr = addr.Unmap()
		for bits := addr.BitLen(); bits >= 0; bits-- {
			prefix := netip.PrefixFrom(addr, bits).Masked()
			if value, found := c.anyMap.Load(prefix); found {
				if rule, ok := value.(rules.Rule); ok {
					return rule
				}
			}
		}
		return c.defaultRule()
	}
	parts := strings.Split(strings.TrimPrefix(hostname, "www."), ".")
	parts = parts[max(0, len(parts)-3):]
	for i := range parts {
		key = strings.Join(parts[i:], ".")
		if value, found := c.anyMap.Load(key); found {
			if rule, ok := value.(rules.Rule); ok {
				return rule
			}
		}
	}
	return c.defaultRule()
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
	if hostname != "*" {
		if len(strings.Split(hostname, ".")) > 3 {
			return "", nil, fmt.Errorf("rule %q: too many domain levels (max 3)", key)
		}
		if err := utils.ValidateDomainName(hostname); err != nil {
			return "", nil, fmt.Errorf("rule %q: %w", key, err)
		}
	}
	return hostname, nil, nil
}

// parseRule создает правило из конфигурационного значения.
func (c *component) parseRule(value string) (*rules.Rule, error) {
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
				cached, _ := c.anyMap.LoadOrStore(u.String(), u)
				return &rules.Rule{Decision: rules.Upstream, Payload: cached}, err
			} else {
				return nil, fmt.Errorf("invalid proxy URL: %w", err)
			}
		}
	}
	return nil, fmt.Errorf("unknown rule")
}
