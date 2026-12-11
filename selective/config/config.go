package config

import "git.overspace/proxy/handlers/config"

// SelectiveConfig конфигурация селективного прокси сервера..
type SelectiveConfig struct {
	// TimeoutConfig задаёт таймауты исходящих соединений для всех маршрутов.
	config.TimeoutConfig
	// Rules сопоставляет доменные суффиксы и CIDR-подсети с правилами обработки прокси запросов.
	Rules map[string]string
}
