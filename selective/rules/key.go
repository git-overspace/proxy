package rules

import (
	"fmt"
	"net/netip"
	"strings"

	"git.overspace/proxy/utils"
)

// Key идентифицирует доменное правило, правило подсети или правило по умолчанию.
type Key struct {
	// Domain содержит нормализованный доменный суффикс или "*".
	Domain string
	// Prefix содержит подсеть, если ключ задан в CIDR.
	Prefix netip.Prefix
}

// String возвращает каноническую строку ключа, которую можно снова передать ParseKey.
func (k Key) String() string {
	if k.Prefix.IsValid() {
		return k.Prefix.String()
	}
	return k.Domain
}

// ParseKey разбирает и нормализует ключ правила.
func ParseKey(key string) (Key, error) {
	if key == "" {
		return Key{}, fmt.Errorf("rule key must not be empty")
	}
	if key == "*" {
		return Key{Domain: "*"}, nil
	}
	if strings.Contains(key, "/") {
		prefix, err := netip.ParsePrefix(key)
		if err != nil {
			return Key{}, fmt.Errorf("rule %q: %w", key, err)
		}
		if addr := prefix.Addr(); addr.Is4In6() {
			const mappedPrefixBits = 96
			if prefix.Bits() < mappedPrefixBits {
				return Key{}, fmt.Errorf("rule %q: IPv4-mapped prefix length must be at least /96", key)
			}
			prefix = netip.PrefixFrom(addr.Unmap(), prefix.Bits()-mappedPrefixBits)
		}
		return Key{Prefix: prefix.Masked()}, nil
	}

	hostname := strings.TrimSuffix(strings.ToLower(key), ".")
	if _, err := netip.ParseAddr(hostname); err == nil {
		return Key{}, fmt.Errorf("IP rule key requires a CIDR prefix")
	}
	if err := utils.ValidateDomainName(hostname); err != nil {
		return Key{}, fmt.Errorf("rule %q: %w", key, err)
	}
	return Key{Domain: strings.Join(DomainLabels(hostname), ".")}, nil
}

// DomainLabels оставляет не более трёх правых меток домена, исключая www на третьем уровне.
// Домен передаётся в нижнем регистре, без порта и завершающей точки.
func DomainLabels(hostname string) []string {
	parts := strings.Split(hostname, ".")
	parts = parts[max(0, len(parts)-3):]
	if len(parts) == 3 && parts[0] == "www" {
		parts = parts[1:]
	}
	return parts
}
