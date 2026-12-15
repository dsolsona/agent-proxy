package gateway

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"agent-proxy/internal/config"
)

func reserve(t *testing.T, n int) []config.Config {
	t.Helper()
	var modes []config.Config
	for range n {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		a := l.Addr().(*net.TCPAddr).AddrPort()
		modes = append(modes, config.Config{Worker: "test", Peer: a.Addr(), Listen: a, HTTP: config.Policy{Mode: "allowlist", Allow: []string{"example.invalid"}, Ports: []uint16{443}}})
	}
	return modes
}

func rebind(t *testing.T, a netip.AddrPort) {
	t.Helper()
	l, err := net.Listen("tcp4", a.String())
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
}

func TestStartupRollback(t *testing.T) {
	c := reserve(t, 4)
	t.Setenv("CTL", strings.Repeat("x", 32))
	t.Setenv("PASS", strings.Repeat("y", 32))
	c[1].Postgres = &config.Postgres{Control: config.SecretSource{Env: "CTL"}, Password: config.SecretSource{Env: "PASS"}, Resources: map[string]config.Resource{"db": {Always: true, Port: c[3].Listen.Port()}}}
	for _, busy := range []bool{true, false} {
		var logs bytes.Buffer
		if busy {
			l, err := net.Listen("tcp4", c[2].Listen.String())
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
		} else {
			c[2].MCP = &config.MCP{Token: config.SecretSource{File: t.TempDir() + "/missing"}}
		}
		if err := Run(t.Context(), c[:3], slog.New(slog.NewTextHandler(&logs, nil))); err == nil || strings.Contains(logs.String(), "ready") || strings.Contains(logs.String(), "allow") {
			t.Fatal(err, logs.String())
		}
		for _, i := range []int{0, 1, 3} {
			rebind(t, c[i].Listen)
		}
	}
}

func TestShutdown(t *testing.T) {
	for _, fail := range []bool{true, false} {
		modes := reserve(t, 1)
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		bound := make(chan net.Listener, 1)
		listen := func(network, addr string) (net.Listener, error) {
			l, e := net.Listen(network, addr)
			bound <- l
			return l, e
		}
		done := make(chan error, 1)
		go func() { done <- run(ctx, modes, slog.Default(), listen, nil) }()
		l := <-bound
		if fail {
			l.Close()
		} else {
			cancel()
		}
		if err := <-done; (err != nil) != fail {
			t.Fatal(err)
		}
		cancel()
		rebind(t, modes[0].Listen)
		if err := Run(ctx, modes, slog.Default()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestShutdownHijacked(t *testing.T) {
	for _, method := range []string{"CONNECT", "GET"} {
		c := connections{hijacked: map[net.Conn]bool{}}
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer raw.Close()
			if method == "GET" {
				io.WriteString(raw, "HTTP/1.1 101 Switching Protocols\r\n\r\n")
			} else {
				io.WriteString(raw, "HTTP/1.1 200 OK\r\n\r\n")
			}
			io.Copy(io.Discard, raw)
		})
		s := httptest.NewUnstartedServer(c.guard(h, netip.MustParseAddr("127.0.0.1"), slog.Default()))
		s.Config.ConnState = c.state
		s.Config.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
			return context.WithValue(ctx, connKey{}, conn)
		}
		s.Start()
		conn, err := net.Dial("tcp", s.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		conn.SetDeadline(time.Now().Add(2 * time.Second))
		io.WriteString(conn, method+" / HTTP/1.1\r\nHost: local\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		b := bufio.NewReader(conn)
		if _, err = b.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
		c.stop()
		c.stop()
		if _, err = io.Copy(io.Discard, b); err != nil {
			t.Fatal(err)
		}
		conn.Close()
		c.handlers.Wait()
		s.Close()
	}
}
