package proxy

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"agent-proxy/internal/config"
)

func fixture(log io.Writer) *Handler {
	return New(config.Config{Peer: netip.MustParseAddr("127.0.0.1"), HTTP: config.Policy{Mode: "allowlist", Allow: []string{"example.com"}, Ports: []uint16{80, 443}}}, slog.New(slog.NewJSONHandler(log, nil)))
}

func TestBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, method, target, peer string
		ips                        []netip.Addr
		status                     int
	}{
		{"wrong peer", "GET", "http://example.com/", "127.0.0.2:1234", nil, 403},
		{"domain", "CONNECT", "other.org:443", "", nil, 403},
		{"port", "CONNECT", "example.com:22", "", nil, 403},
		{"no port", "CONNECT", "example.com", "", nil, 400},
		{"userinfo", "GET", "http://token@example.com/", "", nil, 400},
		{"origin form", "GET", "/", "", nil, 400},
		{"dns failed", "GET", "http://example.com/", "", []netip.Addr{}, 502},
		{"mixed dns", "CONNECT", "example.com:443", "", []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("169.254.169.254")}, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := fixture(io.Discard)
			h.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
				if tc.ips == nil {
					t.Error("unexpected DNS lookup")
				}
				return tc.ips, nil
			}
			h.dial = func(context.Context, string, string) (net.Conn, error) {
				t.Error("unexpected dial")
				return nil, errors.New("denied")
			}
			req := httptest.NewRequest(tc.method, tc.target, nil)
			req.RemoteAddr = "127.0.0.1:1234"
			if tc.peer != "" {
				req.RemoteAddr = tc.peer
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("got %d, want %d", w.Code, tc.status)
			}
		})
	}
}

func TestForwardHTTP(t *testing.T) {
	var logs bytes.Buffer
	h := fixture(&logs)
	h.lookup = func(_ context.Context, network, name string) ([]netip.Addr, error) {
		if network != "ip4" || name != "example.com." {
			t.Errorf("lookup %s %s", network, name)
		}
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}
	client, origin := pipe(t)
	h.dial = func(_ context.Context, network, addr string) (net.Conn, error) {
		if network != "tcp4" || addr != "1.1.1.1:80" {
			t.Errorf("unexpected dial %s %s", network, addr)
		}
		return client, nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer origin.Close()
		r, err := http.ReadRequest(bufio.NewReader(origin))
		if err != nil {
			t.Error(err)
			return
		}
		if r.Host != "example.com" || r.RequestURI != "/private?token=hidden" || r.Header.Get("Proxy-Authorization") != "" || r.Header.Get("X-Forwarded-For") != "" {
			t.Errorf("bad forwarded request: %v", r)
		}
		io.WriteString(origin, "HTTP/1.1 302 Found\r\nLocation: http://other.org/\r\nContent-Length: 2\r\n\r\nok")
	}()
	guest, downstream := pipe(t)
	server := http.Server{Handler: h}
	t.Cleanup(func() { server.Close() })
	go server.Serve(&singleListener{peerConn{downstream}})
	transport := http.Transport{
		Proxy:             http.ProxyURL(&url.URL{Scheme: "http", Host: "gateway:3128"}),
		DialContext:       func(context.Context, string, string) (net.Conn, error) { return guest, nil },
		DisableKeepAlives: true,
	}
	r, err := http.NewRequestWithContext(t.Context(), "GET", "http://example.com/private?token=hidden", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Proxy-Authorization", "Basic hidden")
	r.Header.Set("X-Forwarded-For", "hidden")
	resp, err := transport.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	<-done
	server.Close()
	if resp.StatusCode != 302 || string(body) != "ok" || strings.Contains(logs.String(), "hidden") || strings.Contains(logs.String(), "private") {
		t.Fatalf("status %d audit %s", resp.StatusCode, logs.String())
	}
}

func pipe(t *testing.T) (net.Conn, net.Conn) {
	a, b := net.Pipe()
	for _, c := range []net.Conn{a, b} {
		c.SetDeadline(time.Now().Add(5 * time.Second))
		t.Cleanup(func() { c.Close() })
	}
	return a, b
}

// Feed a real HTTP server one connection without requiring a TCP socket.
type singleListener struct{ conn net.Conn }

func (l *singleListener) Accept() (net.Conn, error) {
	if l.conn == nil {
		return nil, io.EOF
	}
	c := l.conn
	l.conn = nil
	return c, nil
}
func (*singleListener) Close() error   { return nil }
func (*singleListener) Addr() net.Addr { return &net.TCPAddr{Port: 3128} }

type peerConn struct{ net.Conn }

func (peerConn) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234} }

func TestConnect(t *testing.T) {
	h := fixture(io.Discard)
	h.cfg.HTTP.Mode = "allow_all"
	guest, downstream := pipe(t)
	upstream, origin := pipe(t)
	h.dial = func(_ context.Context, _, addr string) (net.Conn, error) {
		if addr != "1.1.1.1:443" {
			t.Error(addr)
		}
		return upstream, nil
	}
	done := make(chan struct{})
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		h.ServeHTTP(w, r)
	})}
	t.Cleanup(func() { server.Close() })
	go server.Serve(&singleListener{peerConn{downstream}})
	if _, err := io.WriteString(guest, "CONNECT 1.1.1.1:443 HTTP/1.1\r\nHost: 1.1.1.1:443\r\n\r\nearly"); err != nil {
		t.Fatal(err)
	}
	expect := func(c net.Conn, s string) {
		t.Helper()
		b := make([]byte, len(s))
		if _, err := io.ReadFull(c, b); err != nil || string(b) != s {
			t.Fatalf("expected %q, got %q: %v", s, b, err)
		}
	}
	expect(guest, "HTTP/1.1 200 Connection Established\r\n\r\n")
	expect(origin, "early")
	io.WriteString(guest, "hello")
	expect(origin, "hello")
	io.WriteString(origin, "world")
	expect(guest, "world")
	guest.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("leaked tunnel")
	}
}
