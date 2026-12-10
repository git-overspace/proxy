package tunnel

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

type proxyStatusError int

// Error возвращает сообщение с HTTP-статусом ответа вышестоящего прокси на CONNECT.
func (status proxyStatusError) Error() string {
	return fmt.Sprintf("proxy CONNECT returned HTTP %d", status)
}

func (h *component) dial(ctx context.Context, target string) (net.Conn, io.Reader, error) {
	if h.proxyURL == nil {
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", target)
		return conn, conn, err
	}
	scheme := strings.ToLower(h.proxyURL.Scheme)
	switch scheme {
	case "socks5", "socks5h":
		conn, err := dialSOCKS5(ctx, h.proxyURL, target)
		return conn, conn, err
	case "http", "https":
		dial := (&net.Dialer{}).DialContext
		if scheme == "https" {
			dial = (&tls.Dialer{Config: &tls.Config{
				ServerName: h.proxyURL.Hostname(),
				NextProtos: []string{"http/1.1"},
			}}).DialContext
		}
		conn, err := dial(ctx, "tcp", h.proxyURL.Host)
		if err != nil {
			return nil, nil, err
		}
		return dialHTTP(ctx, conn, target, h.proxyURL.User)
	default:
		return nil, nil, fmt.Errorf("unsupported proxy scheme: %s", h.proxyURL.Scheme)
	}
}

func dialHTTP(ctx context.Context, conn net.Conn, target string, user *url.Userinfo) (net.Conn, io.Reader, error) {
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
		if status/100 == 1 && status != http.StatusSwitchingProtocols {
			continue
		}
		if status/100 != 2 {
			err = proxyStatusError(status)
		}
		break
	}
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
