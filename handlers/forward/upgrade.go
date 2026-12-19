package forward

import (
	"bufio"
	"net"
	"net/http"
)

// upgradeWriter сохраняет за обработчиком возможность закрыть сокет после Hijack.
type upgradeWriter struct {
	http.ResponseWriter
	owner   *component
	request *request
}

// Unwrap возвращает исходный ResponseWriter для http.ResponseController.
func (w *upgradeWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// Hijack захватывает соединение и регистрирует его, если остановка не началась.
func (w *upgradeWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c := w.owner
	c.mu.Lock()
	stopping := c.done != nil
	c.mu.Unlock()
	if stopping {
		return nil, nil, http.ErrServerClosed
	}

	conn, buf, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	c.mu.Lock()
	// Hijack выполняется без mu: если stop уже снял свой снимок запросов,
	// он не увидит этот сокет. Закрываем его здесь вместо регистрации.
	if c.done != nil {
		c.mu.Unlock()
		conn.Close()
		return nil, nil, http.ErrServerClosed
	}
	w.request.conn = conn
	c.mu.Unlock()
	return conn, buf, nil
}
