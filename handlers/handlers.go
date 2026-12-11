package handlers

import "git.overspace/proxy/handlers/config"

// TimeoutConfig задаёт параметры таймаутов.
type TimeoutConfig = config.TimeoutConfig

// Config задаёт таймауты и вышестоящий прокси для обработчика с одним маршрутом.
type Config = config.HandlerConfig
