package proxy

import (
	"net/http"
)

// ServeHTTP обрабатывает входящий HTTP-запрос.
func (c *component) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	hostname := r.URL.Hostname()
	switch {
	case r.ProtoMajor != 1:
		// HTTP/2.0 не поддерживается
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
	case IsLocalHost(hostname):
		// Запросы на локальные ресурсы запрещены
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
	case r.Method == "CONNECT":
		// Использован CONNECT метод, HTTP-proxy запрос на установление туннеля к internet ресурсу.
		c.selectRoute(hostname).connectHandler.ServeHTTP(w, r)
	case r.URL.IsAbs():
		// Использована абсолютная форма URL, обычный HTTP-proxy запрос к internet ресурсу.
		c.selectRoute(hostname).forwardHandler.ServeHTTP(w, r)
	default:
		// Все остальное запрещено
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
	}
}
