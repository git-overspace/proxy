package selector

import (
	"net/url"

	"git.overspace/proxy/selective/rules"
)

// Selector интерфейс выбора подходящего правила обработки запроса.
type Selector interface {
	// SelectFor возвращает правило для заданного хоста, а при отсутствии совпадения — правило по умолчанию.
	SelectFor(host string) rules.Rule
	// Upstreams возвращает список адресов вышестоящих прокси задействованных в правилах.
	Upstreams() []*url.URL
}

// SelectorFactory фабрика создающая/возвращающая компонент с интерфейсом [Selector].
type SelectorFactory func(rules map[string]string) (Selector, error)
