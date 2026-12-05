package rules

import (
	"fmt"
	"net/netip"
	"strings"
)

// Selector определяет подходящее правило для адреса назначения.
type Selector interface {
	// Select возвращает ключ настроенного правила либо false, если совпадений нет.
	// host должен быть нормализованным именем или IP-адресом без порта.
	Select(host string) (string, bool)
}

type component struct {
	domains  map[string]struct{}
	networks map[netip.Prefix]string
}

// New создаёт селектор по нормализованным доменным суффиксам и CIDR-подсетям.
func New(keys []string) (Selector, error) {
	c := &component{
		domains:  make(map[string]struct{}),
		networks: make(map[netip.Prefix]string),
	}
	for _, key := range keys {
		if key == "" {
			return nil, fmt.Errorf("rule key must not be empty")
		}
		if !strings.Contains(key, "/") {
			c.domains[key] = struct{}{}
			continue
		}
		prefix, err := netip.ParsePrefix(key)
		if err != nil {
			return nil, fmt.Errorf("rule %q: %w", key, err)
		}
		prefix = prefix.Masked()
		if previous, ok := c.networks[prefix]; ok {
			return nil, fmt.Errorf("rules %q and %q select the same network", previous, key)
		}
		c.networks[prefix] = key
	}
	return c, nil
}

// Select возвращает ключ подходящего правила.
func (c *component) Select(host string) (string, bool) {
	var matched string
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		for bits := 0; bits <= addr.BitLen(); bits++ {
			prefix := netip.PrefixFrom(addr, bits).Masked()
			if key, ok := c.networks[prefix]; ok {
				matched = key
			}
		}
		return matched, matched != ""
	}

	parts := strings.Split(strings.TrimPrefix(host, "www."), ".")
	parts = parts[max(0, len(parts)-3):]
	for i := len(parts) - 1; i >= 0; i-- {
		key := strings.Join(parts[i:], ".")
		if _, ok := c.domains[key]; !ok {
			break
		}
		matched = key
	}
	return matched, matched != ""
}
