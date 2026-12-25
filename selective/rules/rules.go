package rules

import (
	"context"
	"errors"
	"net/url"
)

// Decision определяет способ обработки входящего соединения в правиле.
type Decision int

const (
	// Reset предписывает закрыть соединение без пояснений
	Reset Decision = iota
	// Error предписывает ответить HTTP кодом ошибки.
	Error
	// Direct предписывает провести прямую (на месте) обработку запроса.
	Direct
	// Upstream предписывает передать запрос на обработку вышестоящему прокси.
	Upstream
)

// Правило обработки запроса.
type Rule struct {
	// Decision задаёт способ обработки запроса.
	Decision Decision
	// Payload "полезная нагрузка" правила.
	Payload any
}

// Entry задаёт ключ и значение правила в формате конфигурации.
type Entry struct {
	// Key задаёт доменный суффикс, подсеть или ключ по умолчанию.
	Key string
	// Value задаёт действие для этого ключа.
	Value string
}

// EntryIssue описывает ошибку поля в одном элементе пакета правил.
type EntryIssue struct {
	// Index задаёт индекс элемента, начиная с нуля.
	Index int
	// Key содержит исходный ключ элемента.
	Key string
	// Field указывает ошибочное поле: key или value.
	Field string
	// Message объясняет причину отклонения поля.
	Message string
}

// BatchError сообщает об отклонении пакета правил целиком.
type BatchError struct {
	// Issues содержит ошибки элементов в порядке их следования в пакете.
	Issues []EntryIssue
}

// Error возвращает общее сообщение об ошибке пакета.
func (e *BatchError) Error() string {
	return "Invalid rule batch"
}

// ErrPersistence указывает, что селектор не смог сохранить изменение правил.
var ErrPersistence = errors.New("proxy rules storage failed")

// Selector интерфейс выбора подходящего правила обработки запроса.
type Selector interface {
	// Normalize разбирает значение правила и возвращает его каноническую строку, не меняя селектор.
	Normalize(rule string) (string, error)
	// SetRule добавляет или заменяет правило по ключу. При ошибке прежнее правило сохраняется.
	SetRule(ctx context.Context, key, rule string) error
	// SetRules атомарно добавляет или заменяет правила непустого пакета.
	// При неверных или эквивалентных ключах либо неверных значениях возвращает [BatchError].
	SetRules(ctx context.Context, entries []Entry) error
	// HasRule сообщает, задано ли правило непосредственно для ключа, без поиска совпадений.
	HasRule(key string) bool
	// DelRule удаляет правило из селектора по его ключу
	DelRule(ctx context.Context, key string) error
	// Rules возвращает копию явно заданных правил в формате конфигурации с нормализованными ключами.
	Rules() map[string]string
	// SelectFor возвращает правило для заданного хоста, а при отсутствии совпадения — правило по умолчанию.
	SelectFor(host string) Rule
}

// Error код HTTP ошибки для правил `Rule.Decision == Error`.
func (r *Rule) Error() int {
	if r.Decision == Error {
		if code, ok := r.Payload.(int); ok {
			return code
		}
	}
	return 0
}

// Upstream адрес вышестоящего прокси для правил `Rule.Decision == Upstream`
func (r *Rule) Upstream() *url.URL {
	if r.Decision == Upstream {
		if u, ok := r.Payload.(*url.URL); ok {
			return u
		}
	}
	return nil
}
