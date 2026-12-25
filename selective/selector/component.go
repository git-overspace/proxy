package selector

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strings"
	"sync"

	"git.overspace/proxy/selective/rules"
	"git.overspace/proxy/utils"
)

type component struct {
	mu        sync.RWMutex
	entries   map[rules.Key]rules.Rule
	upstreams map[string]*url.URL
}

// SaveRules получает канонические ключи и значения правил.
type SaveRules func(map[string]string) error

// Editor добавляет к селектору операции с подтверждением записи перед применением правил.
type Editor interface {
	rules.Selector

	// SetRuleBeforeApply вызывает save с проверенным правилом перед его применением.
	SetRuleBeforeApply(key, value string, save SaveRules) error
	// SetRulesBeforeApply вызывает save со всем проверенным пакетом перед его применением.
	SetRulesBeforeApply(entries []rules.Entry, save SaveRules) error
	// DelRuleBeforeApply вызывает remove с нормализованным ключом перед удалением правила.
	DelRuleBeforeApply(key string, remove func(string) error) error
}

// New создает компонент с интерфейсом [rules.Selector].
func New(entries map[string]string) (rules.Selector, error) {
	editor, err := NewEditor(entries)
	if err != nil {
		return nil, err
	}
	return editor, nil
}

// NewEditor загружает начальные правила и возвращает селектор с поддержкой внешней записи.
// Вызывающий код сериализует изменения с внешней записью, чтобы сохранить порядок их применения.
func NewEditor(entries map[string]string) (Editor, error) {
	c := component{
		entries:   make(map[rules.Key]rules.Rule, len(entries)),
		upstreams: make(map[string]*url.URL),
	}
	for key, value := range entries {
		normalized, rule, err := prepareRule(key, value)
		if _, exists := c.entries[normalized]; err != nil || exists {
			return nil, fmt.Errorf("selector rule[%s] fail", key)
		}
		c.storeRule(normalized, rule)
	}
	return &c, nil
}

// Normalize возвращает каноническое значение правила без изменения селектора.
func (c *component) Normalize(value string) (string, error) {
	rule, err := rules.ParseValue(value)
	if err != nil {
		return "", err
	}
	return rules.FormatValue(rule), nil
}

// SetRule добавляет или заменяет правило по нормализованному ключу.
func (c *component) SetRule(_ context.Context, key, value string) error {
	return c.SetRuleBeforeApply(key, value, nil)
}

func prepareRule(key, value string) (rules.Key, rules.Rule, error) {
	nKey, err := rules.ParseKey(key)
	if err != nil {
		return rules.Key{}, rules.Rule{}, fmt.Errorf("wrong rule key: %s", key)
	}
	rule, err := rules.ParseValue(value)
	if err != nil {
		return rules.Key{}, rules.Rule{}, fmt.Errorf("rule[%s] wrong", key)
	}
	return nKey, rule, nil
}

// SetRuleBeforeApply проверяет правило и применяет его после успешного вызова save.
func (c *component) SetRuleBeforeApply(key, value string, save SaveRules) error {
	nKey, rule, err := prepareRule(key, value)
	if err != nil {
		return err
	}
	if save != nil {
		if err := save(map[string]string{nKey.String(): rules.FormatValue(rule)}); err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.storeRule(nKey, rule)
	return nil
}

// SetRules проверяет все элементы и применяет пакет одним обновлением.
func (c *component) SetRules(_ context.Context, entries []rules.Entry) error {
	return c.SetRulesBeforeApply(entries, nil)
}

// SetRulesBeforeApply проверяет пакет и применяет его после успешного вызова save.
func (c *component) SetRulesBeforeApply(entries []rules.Entry, save SaveRules) error {
	if len(entries) == 0 {
		return errors.New("rule batch must not be empty")
	}
	pending := make(map[rules.Key]rules.Rule, len(entries))
	var issues []rules.EntryIssue
	for i, entry := range entries {
		key, keyErr := rules.ParseKey(entry.Key)
		rule, valueErr := rules.ParseValue(entry.Value)
		if keyErr != nil {
			issues = append(issues, rules.EntryIssue{Index: i, Key: entry.Key, Field: "key", Message: "Invalid rule key"})
		} else if _, exists := pending[key]; exists {
			issues = append(issues, rules.EntryIssue{Index: i, Key: entry.Key, Field: "key", Message: "Duplicate normalized rule key"})
		} else {
			// Помечаем ключ даже при неверном значении, чтобы найти все повторы в пакете.
			pending[key] = rule
		}
		if valueErr != nil {
			issues = append(issues, rules.EntryIssue{Index: i, Key: entry.Key, Field: "value", Message: "Invalid rule value"})
		}
	}
	if len(issues) != 0 {
		return &rules.BatchError{Issues: issues}
	}
	if save != nil {
		checked := make(map[string]string, len(pending))
		for key, rule := range pending {
			checked[key.String()] = rules.FormatValue(rule)
		}
		if err := save(checked); err != nil {
			return err
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	for key, rule := range pending {
		c.storeRule(key, rule)
	}
	return nil
}

// storeRule вызывается под mu и сохраняет общий указатель для одинаковых URL вышестоящего прокси.
func (c *component) storeRule(key rules.Key, rule rules.Rule) {
	if upstream := rule.Upstream(); upstream != nil {
		address := upstream.String()
		if cached := c.upstreams[address]; cached != nil {
			rule.Payload = cached
		} else {
			c.upstreams[address] = upstream
		}
	}
	c.entries[key] = rule
}

// HasRule проверяет наличие правила по нормализованному ключу без поиска совпадений.
func (c *component) HasRule(key string) bool {
	nKey, err := rules.ParseKey(key)
	if err != nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, exists := c.entries[nKey]
	return exists
}

// DelRule удаляет правило из селектора по его ключу
func (c *component) DelRule(_ context.Context, key string) error {
	return c.DelRuleBeforeApply(key, nil)
}

// DelRuleBeforeApply удаляет правило после успешного вызова remove.
func (c *component) DelRuleBeforeApply(key string, remove func(string) error) error {
	nKey, err := rules.ParseKey(key)
	if err != nil {
		return nil
	}
	if remove != nil {
		if err := remove(nKey.String()); err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, nKey)
	return nil
}

// Rules возвращает явно заданные правила в формате конфигурации.
func (c *component) Rules() map[string]string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	entries := make(map[string]string, len(c.entries))
	for key, rule := range c.entries {
		entries[key.String()] = rules.FormatValue(rule)
	}
	return entries
}

func (c *component) defaultRule() rules.Rule {
	if rule, found := c.entries[rules.Key{Domain: "*"}]; found {
		return rule
	}
	return rules.Rule{Decision: rules.Direct}
}

// SelectFor implements [rules.Selector].
func (c *component) SelectFor(host string) rules.Rule {
	hostname := utils.NormalizeHostname(host)
	c.mu.RLock()
	defer c.mu.RUnlock()
	if addr, err := netip.ParseAddr(hostname); err == nil {
		addr = addr.Unmap()
		for bits := addr.BitLen(); bits >= 0; bits-- {
			prefix := netip.PrefixFrom(addr, bits).Masked()
			if rule, found := c.entries[rules.Key{Prefix: prefix}]; found {
				return rule
			}
		}
		return c.defaultRule()
	}
	parts := rules.DomainLabels(hostname)
	for i := range parts {
		key := rules.Key{Domain: strings.Join(parts[i:], ".")}
		if rule, found := c.entries[key]; found {
			return rule
		}
	}
	return c.defaultRule()
}
