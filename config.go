package proxy

import (
	"net/url"
	"time"
)

// TimeoutConfig задаёт параметры таймаутов.
type TimeoutConfig struct {
	// DialTimeout задаёт время ожидания установления прокси соединения.
	DialTimeout time.Duration
	// IdleConnTimeout задаёт время простоя прокси соединения после которого оно будет закрыто.
	IdleConnTimeout time.Duration
	// KeepAliveTimeout задает интервал между проверочными запросами (keep-alive probes) для активного сетевого соединения.
	KeepAliveTimeout time.Duration
}

// SimpleConfig конфигурация простого обработчика HTTP-proxy запросов.
type SimpleConfig struct {
	TimeoutConfig
	// ProxyURL задает адрес вышестоящего internet прокси сервера используемого если задан, по умалчиванию.
	ProxyURL *url.URL
}

// SelectiveConfig конфигурация селективного обработчика HTTP-proxy запросов.
type SelectiveConfig struct {
	TimeoutConfig
	// Rules сопоставляет доменные суффиксы и CIDR-подсети с правилами обработки прокси запросов.
	Rules map[string]string
}

// ConfigFactory фабрика конфигураций прокси компонентов.
type ConfigFactory interface {
	// SimpleConfig возвращает конфигурацию простого обработчика HTTP-proxy запросов.
	SimpleConfig() SimpleConfig
	// SelectiveConfig возвращает конфигурацию селективного обработчика HTTP-proxy запросов.
	SelectiveConfig() SelectiveConfig
}
