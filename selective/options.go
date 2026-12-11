package selective

import (
	"git.overspace/proxy"
	"git.overspace/utils/opts"
)

// Options хранит параметры, задаваемые функциями типа [Option].
type Options struct {
	// Options хранит общие настройки HTTP-сервера.
	proxy.Options
}

// Option определяет опцию функции конструктора [New].
type Option = opts.Option[Options]
