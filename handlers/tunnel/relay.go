package tunnel

import (
	"io"
	"net"
	"time"
)

type closeWriter interface{ CloseWrite() error }

// relay пересылает данные в обе стороны, сохраняя байты, оставшиеся в буферах
// после CONNECT. Если сокеты поддерживают half-close, EOF завершает только одно направление.
func (c *component) relay(client, remote net.Conn, clientReader, remoteReader io.Reader) {
	closeBoth := func() {
		client.Close()
		remote.Close()
	}
	defer closeBoth()
	var timer *time.Timer
	if c.idleTimeout > 0 {
		// Общий таймер учитывает трафик в любом направлении.
		timer = time.AfterFunc(c.idleTimeout, closeBoth)
		defer timer.Stop()
	}
	done := make(chan struct{}, 2)
	copyStream := func(dst net.Conn, src io.Reader) {
		defer func() { done <- struct{}{} }()
		_, err := io.Copy(activityWriter{dst, timer, c.idleTimeout}, src)
		if err == nil {
			// Односторонний EOF не должен лишать другую сторону возможности ответить.
			if writer, ok := dst.(closeWriter); ok && writer.CloseWrite() == nil {
				return
			}
		}
		// При ошибке или невозможности half-close закрываем оба сокета,
		// чтобы второе копирование тоже могло завершиться.
		closeBoth()
	}
	go copyStream(remote, clientReader)
	go copyStream(client, remoteReader)
	for range 2 {
		<-done
	}
}

type activityWriter struct {
	writer  io.Writer
	timer   *time.Timer
	timeout time.Duration
}

// Write записывает данные с продлением таймаута простоя.
func (w activityWriter) Write(p []byte) (int, error) {
	if len(p) > 0 && w.timer != nil {
		// Данные уже прочитаны, даже если последующая запись заблокируется.
		w.timer.Reset(w.timeout)
	}
	n, err := w.writer.Write(p)
	if n > 0 && w.timer != nil {
		w.timer.Reset(w.timeout)
	}
	return n, err
}
