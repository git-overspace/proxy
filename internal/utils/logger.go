package utils

import (
	"log"
	"strings"

	projectlog "git.overspace/utils/log"
)

// StdLogger адаптирует журнал для стандартных компонентов HTTP; nil сохраняет их журнал по умолчанию.
func StdLogger(logger projectlog.Logger) *log.Logger {
	if logger == nil {
		return nil
	}
	if std, ok := logger.(*log.Logger); ok {
		return std
	}
	return log.New(loggerWriter{logger}, "", 0)
}

type loggerWriter struct {
	logger projectlog.Logger
}

func (w loggerWriter) Write(p []byte) (int, error) {
	w.logger.Print(strings.TrimSuffix(string(p), "\n"))
	return len(p), nil
}
