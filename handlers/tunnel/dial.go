package tunnel

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
)

type proxyStatusError int

// Error возвращает сообщение с HTTP-статусом ответа вышестоящего прокси на CONNECT.
func (status proxyStatusError) Error() string {
	return fmt.Sprintf("proxy CONNECT returned HTTP %d", status)
}

// connectFailureReason описывает сбой без текста ответа прокси и учётных данных.
func connectFailureReason(err error) string {
	var status proxyStatusError
	var network net.Error
	var dns *net.DNSError
	var certificate *tls.CertificateVerificationError
	switch {
	case errors.As(err, &status):
		return status.Error()
	case errors.As(err, &network) && network.Timeout():
		return "connection timed out"
	case errors.As(err, &dns):
		return "DNS resolution failed"
	case errors.As(err, &certificate):
		return "TLS certificate verification failed"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	default:
		return "connection or handshake error"
	}
}

// dial соединяется с целью напрямую или через вышестоящий прокси.
// Читать нужно из возвращённого Reader: в нём могут остаться данные после согласования туннеля.
func (c *component) dial(ctx context.Context, target string) (net.Conn, io.Reader, error) {
	if c.proxyURL == nil {
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", target)
		return conn, conn, err
	}
	scheme := strings.ToLower(c.proxyURL.Scheme)
	switch scheme {
	case "socks5", "socks5h":
		conn, err := dialSOCKS5(ctx, c.proxyURL, target)
		return conn, conn, err
	case "http", "https":
		dial := (&net.Dialer{}).DialContext
		if scheme == "https" {
			dial = (&tls.Dialer{Config: &tls.Config{
				ServerName: c.proxyURL.Hostname(),
				NextProtos: []string{"http/1.1"},
			}}).DialContext
		}
		conn, err := dial(ctx, "tcp", c.proxyURL.Host)
		if err != nil {
			return nil, nil, err
		}
		return dialHTTP(ctx, conn, target, c.proxyURL.User)
	default:
		return nil, nil, fmt.Errorf("unsupported proxy scheme: %s", c.proxyURL.Scheme)
	}
}

// dialHTTP устанавливает CONNECT по открытому соединению с прокси.
// При ошибке закрывает это соединение; при успехе передаёт его вызывающему коду.
func dialHTTP(ctx context.Context, conn net.Conn, target string, user *url.Userinfo) (net.Conn, io.Reader, error) {
	// Отмена должна прервать не только Dial, но и блокирующее чтение или запись CONNECT.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	request := &http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Host: target},
		Host:   target,
		Header: make(http.Header),
	}
	if user != nil {
		password, _ := user.Password()
		credentials := base64.StdEncoding.EncodeToString([]byte(user.Username() + ":" + password))
		request.Header.Set("Proxy-Authorization", "Basic "+credentials)
	}
	reader := bufio.NewReader(conn)
	err := request.Write(conn)
	for err == nil {
		var response *http.Response
		response, err = http.ReadResponse(reader, request)
		if err != nil {
			break
		}
		status := response.StatusCode
		// Промежуточный ответ не подтверждает туннель; переключение протокола
		// тоже не является успешным ответом на CONNECT.
		if status/100 == 1 && status != http.StatusSwitchingProtocols {
			continue
		}
		if status/100 != 2 {
			err = proxyStatusError(status)
		}
		break
	}
	// Снимаем обработчик отмены перед передачей сокета. Если он уже начал
	// выполняться, сокет нельзя передавать пересылке как рабочий.
	if !stop() {
		err = ctx.Err()
	}
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	// reader сохраняет данные туннеля, прочитанные вместе с HTTP-заголовками.
	return conn, reader, nil
}
