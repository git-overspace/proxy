package proxy_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"git.overspace/proxy"
	"git.overspace/proxy/handlers"
	selectiveconfig "git.overspace/proxy/selective/config"
	selectivehandler "git.overspace/proxy/selective/handler"
	"git.overspace/proxy/selective/selector"
	simplehandler "git.overspace/proxy/simple/handler"
	"git.overspace/utils/log"
)

type upstreamFactory func(*url.URL, log.Logger) (proxy.Handler, error)

func simpleUpstream(upstream *url.URL, logger log.Logger) (proxy.Handler, error) {
	return simplehandler.New(handlers.Config{ProxyURL: upstream}, logger)
}

func selectiveUpstream(upstream *url.URL, logger log.Logger) (proxy.Handler, error) {
	s, err := selector.New()
	if err != nil {
		return nil, err
	}
	return selectivehandler.New(s, selectiveconfig.SelectiveConfig{
		Rules: map[string]string{"*": "PROXY=" + upstream.String()},
	}, logger)
}

func TestHTTPSUpstream(t *testing.T) {
	const child = "OVERSPACE_TEST_HTTPS_UPSTREAM"
	if os.Getenv(child) != "1" {
		// x509.SetFallbackRoots действует на весь процесс и вызывается только один раз.
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHTTPSUpstream$")
		cmd.Env = append(os.Environ(), child+"=1", "GODEBUG=x509usefallbackroots=1")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("HTTPS integration: %v\n%s", err, output)
		}
		return
	}

	const target = "example.test:80"
	peer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 1 || r.Host != target || r.Header.Get("Proxy-Authorization") != "Basic dXNlcjpwYXNz" {
			t.Errorf("upstream request: %s %s via %s, auth present: %t", r.Method, r.Host, r.Proto,
				r.Header.Get("Proxy-Authorization") != "")
			http.Error(w, "unexpected upstream request", http.StatusBadRequest)
			return
		}
		if r.Method != http.MethodConnect {
			if !r.URL.IsAbs() || r.URL.Path != "/resource" {
				t.Errorf("forwarded URL = %s", r.URL)
			}
			io.WriteString(w, "HTTPS forward")
			return
		}
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\nbanner:"); err != nil {
			t.Error(err)
			return
		}
		if _, err := io.Copy(conn, rw.Reader); err != nil {
			t.Error(err)
		}
	}))
	peer.EnableHTTP2 = true
	peer.TLS = &tls.Config{NextProtos: []string{"h2", "http/1.1"}}
	peer.StartTLS()
	t.Cleanup(peer.Close)

	wrongName := testTLSUpstream(t, false)
	untrusted := testTLSUpstream(t, true)
	roots := x509.NewCertPool()
	roots.AddCert(peer.Certificate())
	roots.AddCert(wrongName.Certificate())
	x509.SetFallbackRoots(roots)

	upstream, err := url.Parse(peer.URL)
	if err != nil {
		t.Fatal(err)
	}
	upstream.User = url.UserPassword("user", "pass")
	for _, factory := range []struct {
		name string
		new  upstreamFactory
	}{{"simple", simpleUpstream}, {"selective", selectiveUpstream}} {
		t.Run(factory.name, func(t *testing.T) {
			handler, local := startUpstreamProxy(t, factory.new, upstream)
			checkUpstreamGET(t, local, target, http.StatusOK, "HTTPS forward")
			conn, reader := startUpstreamCONNECT(t, local, target, http.StatusOK)
			if _, err := io.WriteString(conn, "ping"); err != nil {
				t.Fatal(err)
			}
			checkUpstreamBytes(t, reader, "banner:ping")
			closeActiveUpstream(t, handler, conn, reader)
		})
	}
	for _, badPeer := range []struct {
		name string
		peer *httptest.Server
	}{{"wrong name", wrongName}, {"untrusted certificate", untrusted}} {
		t.Run(badPeer.name, func(t *testing.T) {
			upstream, err := url.Parse(badPeer.peer.URL)
			if err != nil {
				t.Fatal(err)
			}
			_, local := startUpstreamProxy(t, selectiveUpstream, upstream)
			checkUpstreamGET(t, local, target, http.StatusBadGateway, "")
			startUpstreamCONNECT(t, local, target, http.StatusBadGateway)
		})
	}
}

func TestSOCKSUpstream(t *testing.T) {
	const domain = "example.test:80"
	const ipv6 = "[2001:db8::1]:443"
	for _, tt := range []struct {
		scheme string
		user   *url.Userinfo
	}{{"socks5", nil}, {"socks5h", url.UserPassword("user", "pass")}} {
		t.Run(tt.scheme, func(t *testing.T) {
			// Обе схемы передают доменное имя SOCKS-серверу без локального DNS.
			address := socksTestPeer(t, tt.user,
				socksTestSession{target: domain, serve: func(c net.Conn) error {
					req, err := http.ReadRequest(bufio.NewReader(c))
					if err != nil {
						return err
					}
					if req.URL.IsAbs() || req.URL.Path != "/resource" || req.Host != domain {
						return fmt.Errorf("unexpected tunneled HTTP request: %s %s", req.Host, req.URL)
					}
					_, err = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 4\r\nConnection: close\r\n\r\nSOCK")
					return err
				}},
				socksTestSession{target: ipv6, serve: func(c net.Conn) error {
					data, err := io.ReadAll(c)
					if err != nil {
						return err
					}
					_, err = fmt.Fprintf(c, "after EOF:%s", data)
					return err
				}},
			)
			_, local := startUpstreamProxy(t, selectiveUpstream, &url.URL{Scheme: tt.scheme, Host: address, User: tt.user})
			checkUpstreamGET(t, local, domain, http.StatusOK, "SOCK")
			conn, reader := startUpstreamCONNECT(t, local, ipv6, http.StatusOK)
			if _, err := io.WriteString(conn, "ping"); err != nil {
				t.Fatal(err)
			}
			if err := conn.CloseWrite(); err != nil {
				t.Fatal(err)
			}
			checkUpstreamBytes(t, reader, "after EOF:ping")
		})
	}
	t.Run("forced close", func(t *testing.T) {
		address := socksTestPeer(t, nil, socksTestSession{target: domain, serve: func(c net.Conn) error {
			_, err := io.Copy(c, c)
			return err
		}})
		upstream := &url.URL{Scheme: "socks5", Host: address}
		handler, local := startUpstreamProxy(t, simpleUpstream, upstream)
		conn, reader := startUpstreamCONNECT(t, local, domain, http.StatusOK)
		if _, err := io.WriteString(conn, "ping"); err != nil {
			t.Fatal(err)
		}
		checkUpstreamBytes(t, reader, "ping")
		closeActiveUpstream(t, handler, conn, reader)
	})
	t.Run("invalid password", func(t *testing.T) {
		auth := url.UserPassword("user", "test-invalid-password")
		address := socksTestPeer(t, auth, socksTestSession{target: domain, rejectAuth: true})
		upstream := &url.URL{Scheme: "socks5", User: auth, Host: address}
		_, local := startUpstreamProxy(t, simpleUpstream, upstream)
		startUpstreamCONNECT(t, local, domain, http.StatusBadGateway)
	})
}

func startUpstreamProxy(t *testing.T, factory upstreamFactory, upstream *url.URL) (proxy.Handler, *url.URL) {
	t.Helper()
	handler, err := factory(upstream, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(func() {
		handler.Close()
		server.Close()
	})
	local, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return handler, local
}

func checkUpstreamGET(t *testing.T, proxyURL *url.URL, target string, status int, wantBody string) {
	t.Helper()
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	response, err := client.Get("http://" + target + "/resource")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != status || string(body) != wantBody {
		t.Fatalf("GET: got %d %q, err=%v; want %d %q", response.StatusCode, body, err, status, wantBody)
	}
}

func startUpstreamCONNECT(t *testing.T, proxyURL *url.URL, target string, status int) (*net.TCPConn, *bufio.Reader) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", proxyURL.Host, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != status {
		t.Fatalf("CONNECT: got %d, want %d", response.StatusCode, status)
	}
	if status == http.StatusBadGateway {
		defer response.Body.Close()
		checkUpstreamBytes(t, response.Body, "Bad Gateway\n")
	}
	return conn.(*net.TCPConn), reader
}

func checkUpstreamBytes(t *testing.T, reader io.Reader, want string) {
	t.Helper()
	data := make([]byte, len(want))
	if _, err := io.ReadFull(reader, data); err != nil || string(data) != want {
		t.Fatalf("read = %q, %v; want %q", data, err, want)
	}
}

func closeActiveUpstream(t *testing.T, handler proxy.Handler, conn net.Conn, reader *bufio.Reader) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := handler.Shutdown(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Shutdown with an active tunnel = %v; want context.Canceled", err)
	}
	if _, err := io.WriteString(conn, "after shutdown"); err != nil {
		t.Fatal(err)
	}
	checkUpstreamBytes(t, reader, "after shutdown")
	if err := handler.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ReadByte(); err != io.EOF {
		t.Fatalf("read after Close = %v; want EOF", err)
	}
}

func testTLSUpstream(t *testing.T, validName bool) *httptest.Server {
	t.Helper()
	key, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{"proxy.test"},
	}
	if validName {
		cert.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, key, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("forwarded request despite invalid TLS certificate")
		w.WriteHeader(http.StatusOK)
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: privateKey}}}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

type socksTestSession struct {
	target     string
	rejectAuth bool
	serve      func(net.Conn) error
}

func socksTestPeer(t *testing.T, user *url.Userinfo, sessions ...socksTestSession) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		for _, session := range sessions {
			conn, err := listener.Accept()
			if err != nil {
				done <- err
				return
			}
			conn.SetDeadline(time.Now().Add(5 * time.Second))
			err = socksTestHandshake(conn, session.target, user, session.rejectAuth)
			if err == nil && !session.rejectAuth {
				err = session.serve(conn)
			}
			conn.Close()
			if err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	t.Cleanup(func() {
		listener.Close()
		if err := <-done; err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("SOCKS peer: %v", err)
		}
	})
	return listener.Addr().String()
}

func socksTestHandshake(conn net.Conn, target string, user *url.Userinfo, rejectAuth bool) error {
	greeting, method := []byte{5, 1, 0}, byte(0)
	if user != nil {
		greeting, method = []byte{5, 2, 0, 2}, 2
	}
	if err := expectSOCKSBytes(conn, greeting); err != nil {
		return err
	}
	if _, err := conn.Write([]byte{5, method}); err != nil {
		return err
	}
	if user != nil {
		username := user.Username()
		password, _ := user.Password()
		request := append([]byte{1, byte(len(username))}, username...)
		request = append(append(request, byte(len(password))), password...)
		if err := expectSOCKSBytes(conn, request); err != nil {
			return err
		}
		if rejectAuth {
			_, err := conn.Write([]byte{1, 1})
			return err
		}
		if _, err := conn.Write([]byte{1, 0}); err != nil {
			return err
		}
	}

	host, portText, err := net.SplitHostPort(target)
	if err != nil {
		return err
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return err
	}
	want := []byte{5, 1, 0}
	if addr, err := netip.ParseAddr(host); err == nil {
		want = append(append(want, 4), addr.AsSlice()...)
	} else {
		want = append(append(want, 3, byte(len(host))), host...)
	}
	if err := expectSOCKSBytes(conn, binary.BigEndian.AppendUint16(want, uint16(port))); err != nil {
		return err
	}
	_, err = conn.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0})
	return err
}

func expectSOCKSBytes(reader io.Reader, want []byte) error {
	got := make([]byte, len(want))
	if _, err := io.ReadFull(reader, got); err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return errors.New("unexpected SOCKS handshake data")
	}
	return nil
}
