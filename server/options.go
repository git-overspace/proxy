package server

import (
	"net"

	"git.overspace/utils/opts"
)

type options struct {
	onListening []func(addr net.Addr)
}

// Option определяет опцию конструктора [New].
type Option = opts.Option[options]

// WithOnListening устанавливает обработчик события "запуск слушателя".
func WithOnListening(onListening func(addr net.Addr)) Option {
	return func(o *options) {
		o.onListening = append(o.onListening, onListening)
	}
}
