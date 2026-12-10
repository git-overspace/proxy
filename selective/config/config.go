package config

import "git.overspace/proxy/simple/config"

// SelectiveConfig конфигурация селективного прокси сервера..
type SelectiveConfig struct {
	config.TimeoutConfig
	// Rules сопоставляет доменные суффиксы и CIDR-подсети с правилами обработки прокси запросов.
	Rules map[string]string
}
