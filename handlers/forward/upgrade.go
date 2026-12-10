package forward

import (
	"bufio"
	"net"
	"net/http"
)

type upgradeWriter struct {
	http.ResponseWriter
	owner *component
	conn  net.Conn
}

// Unwrap возвращает исходный ResponseWriter для http.ResponseController.
func (w *upgradeWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// Hijack захватывает соединение и регистрирует его, если остановка не началась.
func (w *upgradeWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c := w.owner
	c.upgradeMu.Lock()
	stopping := c.upgradeDone != nil
	c.upgradeMu.Unlock()
	if stopping {
		return nil, nil, http.ErrServerClosed
	}

	conn, buf, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	c.upgradeMu.Lock()
	if c.upgradeDone != nil {
		c.upgradeMu.Unlock()
		conn.Close()
		return nil, nil, http.ErrServerClosed
	}
	w.conn = conn
	c.upgrades[w] = struct{}{}
	c.upgradeMu.Unlock()
	return conn, buf, nil
}

func (w *upgradeWriter) release() {
	if w.conn == nil {
		return
	}
	c := w.owner
	c.upgradeMu.Lock()
	defer c.upgradeMu.Unlock()
	delete(c.upgrades, w)
	if c.upgradeDone != nil && len(c.upgrades) == 0 {
		close(c.upgradeDone)
	}
}
