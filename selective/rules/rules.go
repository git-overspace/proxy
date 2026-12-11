package rules

import (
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

// Selector интерфейс выбора подходящего правила обработки запроса.
type Selector interface {
	// AddRule формирует правило из строкового пары (ключ, значение) и добавляет в селектор.
	AddRule(key, rule string) error
	// RemoveRule удаляет правило из селектора по его ключу
	RemoveRule(key string)
	// SelectFor возвращает правило для заданного хоста, а при отсутствии совпадения — правило по умолчанию.
	SelectFor(host string) Rule
}

// SelectorFactory фабрика создающая/возвращающая компонент с интерфейсом [selector.Selector].
type SelectorFactory func() (Selector, error)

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
