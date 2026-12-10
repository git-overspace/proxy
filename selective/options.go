package selective

import (
	"git.overspace/proxy/selective/selector"
	"git.overspace/utils/opts"
)

type options struct {
	selectorFactory selector.SelectorFactory
}

// Option определяет опцию функции конструктора [New].
type Option = opts.Option[options]

// WithSelector переназначает фабрику селектора правил.
func WithSelector(selectorFactory selector.SelectorFactory) Option {
	return func(o *options) {
		o.selectorFactory = selectorFactory
	}
}
