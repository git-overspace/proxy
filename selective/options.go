package selective

import "git.overspace/proxy"

type opts struct {
	selectorFactory SelectorFactory
}

// applyOptions загружает и возвращает опции
func applyOptions(options ...proxy.Option) opts {
	o := opts{
		selectorFactory: newSelector,
	}
	for _, option := range options {
		option(&o)
	}
	return o
}

// WithSelector переназначает фабрику селектора правил.
func WithSelector(selectorFactory SelectorFactory) proxy.Option {
	return func(o any) {
		if o, ok := o.(*opts); ok {
			o.selectorFactory = selectorFactory
		}
	}
}
