package proxy

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"git.overspace/proxy/rules"
)

// Config задаёт параметры компонента HTTP-прокси.
type Config struct {
	// DialTimeout задаёт время ожидания установления прокси соединения.
	DialTimeout time.Duration
	// IdleTimeout задаёт время простоя прокси соединения после которого оно будет закрыто.
	IdleTimeout time.Duration
	// KeepAliveTimeout задает интервал между проверочными запросами (keep-alive probes) для активного сетевого соединения.
	KeepAliveTimeout time.Duration
	// ProxyURL задает адрес вышестоящего internet прокси сервера используемого если задан, по умалчиванию.
	ProxyURL *url.URL
	// Rules сопоставляет доменные суффиксы и CIDR-подсети с действиями.
	Rules map[string]string
	// DefaultRule задаёт действие при отсутствии подходящего правила.
	DefaultRule string
	// Selector позволяет заменить стандартную реализацию поиска правил.
	Selector rules.Selector `mapstructure:"-"`
}

type configFactory interface {
	newConfig() (*newConfig, error)
}

func (c *Config) newConfig() (*newConfig, error) {
	cfg := newConfig{
		dialTimeout:      max(c.DialTimeout, 2*time.Second),
		idleTimeout:      max(c.IdleTimeout, 70*time.Second),
		keepAliveTimeout: max(c.KeepAliveTimeout, 15*time.Second),
		proxyURL:         c.ProxyURL,
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	cfg.defaultAction = action{proxyURL: cfg.proxyURL}
	if len(c.Rules) == 0 {
		return &cfg, nil
	}
	if c.DefaultRule != "" {
		var err error
		cfg.defaultAction, err = parseAction(c.DefaultRule, cfg.proxyURL)
		if err != nil {
			return nil, fmt.Errorf("default_rule: %w", err)
		}
	}
	cfg.rules = make(map[string]action, len(c.Rules))
	keys := make([]string, 0, len(c.Rules))
	for key, value := range c.Rules {
		key = NormalizeHostname(key)
		if _, ok := cfg.rules[key]; ok {
			return nil, fmt.Errorf("duplicate rule %q", key)
		}
		a, err := parseAction(value, cfg.proxyURL)
		if err != nil {
			return nil, fmt.Errorf("rule %q: %w", key, err)
		}
		cfg.rules[key] = a
		keys = append(keys, key)
	}
	var err error
	cfg.selector, err = rules.New(keys)
	if err != nil {
		return nil, err
	}
	if c.Selector != nil {
		cfg.selector = c.Selector
	}
	return &cfg, nil
}
func (c *newConfig) validate() error {
	var err error
	if c.proxyURL != nil {
		c.proxyURL, err = prepareProxyURL(c.proxyURL.String())
	}
	return err
}

func prepareProxyURL(value string) (*url.URL, error) {
	u, err := ValidateProxyURL(value)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "" {
		u.Scheme = "http"
	}
	if u.Scheme != "http" {
		return nil, errors.New("only http scheme support")
	}
	return u, nil
}

type actionKind uint8

const (
	actionRoute actionKind = iota
	actionDrop
	actionHTTP
)

type action struct {
	kind     actionKind
	status   int
	proxyURL *url.URL
}

func parseAction(value string, proxyURL *url.URL) (action, error) {
	switch value {
	case "DROP":
		return action{kind: actionDrop}, nil
	case "DIRECT":
		return action{}, nil
	case "PROXY":
		if proxyURL == nil {
			return action{kind: actionHTTP, status: 504}, nil
		}
		return action{proxyURL: proxyURL}, nil
	}
	if code, ok := strings.CutPrefix(value, "HTTP/"); ok {
		status, err := strconv.Atoi(code)
		if err != nil || status < 400 || status > 599 {
			return action{}, errors.New("HTTP action requires a status from 400 to 599")
		}
		return action{kind: actionHTTP, status: status}, nil
	}
	if address, ok := strings.CutPrefix(value, "PROXY="); ok {
		u, err := prepareProxyURL(address)
		return action{proxyURL: u}, err
	}
	return action{}, errors.New("unknown rule action")
}
