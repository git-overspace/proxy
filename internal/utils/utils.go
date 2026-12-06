package utils

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strings"
)

// ValidateProxyURL проверяет строковое значение задающее адрес прокси сервера.
// Возвращает нормализованное значение, и результат проверки.
func ValidateProxyURL(value string) (*url.URL, error) {
	if !strings.Contains(value, "://") && !strings.HasPrefix(value, "//") {
		value = "//" + value
	}
	u, err := url.Parse(value)
	if err != nil {
		return nil, errors.New("invalid URL syntax")
	}
	if u.Hostname() == "" {
		return nil, errors.New("hostname must be set")
	}
	if u.Port() == "" {
		return nil, errors.New("port must be set")
	}
	if _, _, err := net.SplitHostPort(u.Host); err != nil {
		return nil, err
	}
	if _, err := net.LookupPort("tcp", u.Port()); err != nil {
		return nil, err
	}
	return &url.URL{
		Scheme:   strings.ToLower(u.Scheme),
		User:     u.User,
		Host:     strings.ToLower(u.Host),
		OmitHost: false,
	}, nil
}

// IsLocalHost распознаёт localhost, loopback и unspecified IP, а также пустой хост без DNS-разрешения.
func IsLocalHost(host string) bool {
	addr := NormalizeHostname(host)
	// Пустой хост и unspecified IP при TCP-подключении означают локальную систему.
	if addr == "" || strings.EqualFold(addr, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(addr)
	ip = ip.Unmap()
	return err == nil && (ip.IsLoopback() || ip.IsUnspecified())
}

// NormalizeHostname возвращает имя хоста в нижнем регистре без порта и завершающей точки.
func NormalizeHostname(host string) string {
	hostname, _, err := net.SplitHostPort(host)
	if err != nil {
		hostname = host
	}
	return strings.TrimSuffix(strings.ToLower(hostname), ".")
}

// HasAllowedTLD проверяет принадлежность имени хоста одной из заданных доменных зон.
func HasAllowedTLD(host string, allowTLD []string) bool {
	hostname := NormalizeHostname(host)
	for _, tld := range allowTLD {
		if strings.HasSuffix(hostname, "."+tld) {
			return true
		}
	}
	return false
}

// SystemProxy возвращает системный прокси, если задан.
func SystemProxy() *url.URL {
	systemProxy := os.Getenv("HTTP_PROXY")
	if systemProxy == "" {
		systemProxy = os.Getenv("http_proxy")
	}
	if systemProxyURL, err := ValidateProxyURL(systemProxy); err == nil &&
		(systemProxyURL.Scheme == "" || systemProxyURL.Scheme == "http") {
		if systemProxyURL.Scheme == "" {
			systemProxyURL.Scheme = "http"
		}
		return systemProxyURL
	}
	return nil
}

// ValidateDomainName проверяет синтаксис нормализованного доменного имени без DNS-запросов.
func ValidateDomainName(name string) error {
	if name == "" || len(name) > 253 {
		return errors.New("invalid domain name")
	}
	for label := range strings.SplitSeq(name, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return errors.New("invalid domain name")
		}
		for _, c := range label {
			if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' {
				continue
			}
			return errors.New("invalid domain name")
		}
	}
	return nil
}
