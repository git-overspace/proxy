package config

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

// SimpleConfig задаёт конфигурацию простого прокси-сервера.
type SimpleConfig struct {
	TimeoutConfig
	// ProxyURL задает адрес вышестоящего internet прокси сервера используемого если задан, по умалчиванию.
	ProxyURL *url.URL
}
