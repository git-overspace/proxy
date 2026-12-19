package tunnel

import (
	"context"
	"net"
	"net/url"

	"golang.org/x/net/proxy"
)

// dialSOCKS5 согласует туннель через SOCKS5 и сохраняет возможность закрыть
// только направление записи, если её поддерживает исходный сокет.
func dialSOCKS5(ctx context.Context, upstream *url.URL, target string) (net.Conn, error) {
	var auth *proxy.Auth
	if upstream.User != nil {
		password, _ := upstream.User.Password()
		auth = &proxy.Auth{User: upstream.User.Username(), Password: password}
	}
	transport := new(socksTransport)
	dialer, err := proxy.SOCKS5("tcp", upstream.Host, auth, transport)
	if err != nil {
		return nil, err
	}
	// SOCKS5 реализует ContextDialer и не требует отдельной горутины для вызова Dial.
	conn, err := dialer.(proxy.ContextDialer).DialContext(ctx, "tcp", target)
	if err != nil {
		return nil, err
	}
	// x/net скрывает CloseWrite, поскольку его соединение встраивает net.Conn.
	if writer, ok := transport.conn.(closeWriter); ok {
		conn = socksConn{Conn: conn, closeWriter: writer}
	}
	return conn, nil
}

type socksTransport struct {
	net.Dialer
	conn net.Conn
}

// DialContext сохраняет TCP-соединение с вышестоящим прокси для half-close.
func (d *socksTransport) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	conn, err := d.Dialer.DialContext(ctx, network, address)
	d.conn = conn
	return conn, err
}

type socksConn struct {
	net.Conn
	closeWriter
}
