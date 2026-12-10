package tunnel

import (
	"io"
	"net"
	"time"
)

type closeWriter interface{ CloseWrite() error }

func (h *component) relay(client, remote net.Conn, clientReader, remoteReader io.Reader) {
	closeBoth := func() {
		client.Close()
		remote.Close()
	}
	defer closeBoth()
	var timer *time.Timer
	if h.idleTimeout > 0 {
		// Общий таймер учитывает трафик в любом направлении.
		timer = time.AfterFunc(h.idleTimeout, closeBoth)
		defer timer.Stop()
	}
	done := make(chan struct{}, 2)
	copyStream := func(dst net.Conn, src io.Reader) {
		defer func() { done <- struct{}{} }()
		_, err := io.Copy(activityWriter{dst, timer, h.idleTimeout}, src)
		if err == nil {
			if writer, ok := dst.(closeWriter); ok && writer.CloseWrite() == nil {
				return
			}
		}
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
