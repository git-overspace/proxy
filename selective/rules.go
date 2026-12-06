package selective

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
	// Direct предписывает предписывает провести прямую (на месте) обработку запроса.
	Direct
	// Upstream предписывает предписывает передать запрос на обработку вышестоящему прокси.
	Upstream
)

// Правило обработки запроса.
type Rule struct {
	// Decision задаёт способ обработки запроса.
	Decision Decision
	// Payload "полезная нагрузка" правила.
	Payload any
}

// Error код HTTP ошибки для правил `Rule.Decision == Error`.
func (r *Rule) Error() int {
	if code, ok := r.Payload.(int); ok {
		return code
	}
	return 0
}

// Upstream адрес вышестоящего прокси для правил `Rule.Decision == Upstream`
func (r *Rule) Upstream() *url.URL {
	if u, ok := r.Payload.(*url.URL); ok {
		return u
	}
	return nil
}
