package database

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-proxy/internal/config"
)

func TestLifecycle(t *testing.T) {
	d := t.TempDir()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()
	p := &config.Postgres{Control: config.SecretSource{File: d + "/control"}, Password: config.SecretSource{File: d + "/password"}, First: 17000, Last: 17050, Idle: 150 * time.Millisecond, Resources: map[string]config.Resource{"one": {Port: 17000}, "two": {Port: 17001}, "fixed": {Port: port, Always: true}}}
	c := config.Config{Peer: netip.MustParseAddr("127.0.0.1"), Listen: netip.MustParseAddrPort("127.0.0.1:3132"), Postgres: p}
	for _, file := range []string{p.Control.File, p.Password.File} {
		if err := os.WriteFile(file, []byte(strings.Repeat(file, 3)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m, err := Prepare(t.Context(), c, slog.Default(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Reserve(); err != nil {
		t.Fatal(err)
	}
	m.Start()
	request := func(path string, status int) string {
		req := httptest.NewRequest("POST", "/"+path, nil)
		req.Host = c.Listen.String()
		req.Header.Set("Authorization", "Bearer "+m.control)
		w := httptest.NewRecorder()
		m.ServeHTTP(w, req)
		if w.Code != status {
			t.Errorf("%s: %d", path, w.Code)
		}
		return strings.TrimSpace(w.Body.String())
	}
	request("connect/absent", 403)
	first := request("connect/one", 200)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if request("connect/one", 200) != first {
				t.Error("duplicate")
			}
		})
	}
	wg.Wait()
	request("disconnect", 409)
	conn, err := net.Dial("tcp4", "127.0.0.1:"+first)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	time.Sleep(2 * p.Idle)
	if !strings.Contains(request("connections", 200), "one ") {
		t.Fatal("active session expired")
	}
	conn.Close()
	for deadline := time.Now().Add(3 * time.Second); strings.Contains(request("connections", 200), "one "); {
		if time.Now().After(deadline) {
			t.Fatal("did not expire")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if request("connections", 200) != "fixed "+ln.Addr().String() {
		t.Fatal("always-on expired")
	}
	if request("connect/two", 200) == first {
		t.Fatal("expired port reassigned")
	}
	request("disconnect/two", 200)
	if request("connect/one", 200) != first {
		t.Fatal("port changed")
	}
	request("disconnect/one", 200)
	request("disconnect", 200)
	request("disconnect", 409)
	request("connect/one", 200)
	m.Close()
	request("connections", 403)
}

func TestSecretRotation(t *testing.T) {
	r := config.Resource{Secret: config.SecretSource{Env: "DB_TEST_SECRET"}}
	for _, v := range []string{" one ", "", "two"} {
		t.Setenv("DB_TEST_SECRET", v)
		if password(t.Context(), r) != v {
			t.Fatal("password changed or stale")
		}
	}
}

func TestPasswordBytes(t *testing.T) {
	path := t.TempDir() + "/secret"
	if err := os.WriteFile(path, []byte(" password \n"), 0600); err != nil {
		t.Fatal(err)
	}
	r := config.Resource{Secret: config.SecretSource{File: path}}
	if password(t.Context(), r) != " password \n" {
		t.Fatal("changed v2 password")
	}
	r.LegacyFile = true
	if password(t.Context(), r) != "password" {
		t.Fatal("lost legacy trimming")
	}
}

func TestPin(t *testing.T) {
	ip := netip.MustParseAddr("10.1.2.3")
	excluded := netip.MustParseAddrPort("10.2.3.4:5432")
	if pin([]netip.Addr{ip}, 5432, excluded) != netip.AddrPortFrom(ip, 5432) {
		t.Fatal("wrong destination")
	}
	for _, bad := range []string{"127.0.0.1", "10.2.3.4", "169.254.169.254", "0.0.0.0", "::1"} {
		if pin([]netip.Addr{ip, netip.MustParseAddr(bad)}, 5432, excluded).IsValid() {
			t.Error(bad)
		}
	}
}

func TestDNSDial(t *testing.T) {
	t.Setenv("TEST_UPSTREAM", "synthetic")
	r := config.Resource{Host: "db.example.org", UpstreamPort: 6432, SystemRoots: true, Secret: config.SecretSource{Env: "TEST_UPSTREAM"}}
	queries, dials := 0, 0
	lookup := func(_ context.Context, network, name string) ([]netip.Addr, error) {
		queries++
		if network != "ip4" || name != "db.example.org." {
			t.Fatal("relative query")
		}
		return []netip.Addr{netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("10.0.0.6")}, nil
	}
	dial := func(_ context.Context, network, addr string) (net.Conn, error) {
		dials++
		if network != "tcp4" || addr != "10.0.0.5:6432" {
			t.Fatal("not pinned")
		}
		return nil, net.ErrClosed
	}
	c := upstreamConfig(t.Context(), r, nil, lookup, dial)
	if c == nil || c.TLSConfig == nil || c.TLSConfig.InsecureSkipVerify || c.TLSConfig.ServerName != r.Host || len(c.Fallbacks) != 0 {
		t.Fatal("unsafe TLS settings")
	}
	c.DialFunc(t.Context(), "tcp", "other.invalid:5432")
	if queries != 1 || dials != 1 {
		t.Fatal("unexpected resolution")
	}
}

func leaseFixture(t *testing.T) (*Manager, *httptest.Server) {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(l.Addr().(*net.TCPAddr).Port)
	l.Close()
	m := &Manager{policy: &config.Postgres{Idle: time.Minute, Resources: map[string]config.Resource{"db": {Port: port, Role: "reader", Database: "app"}}}, log: slog.Default(), control: strings.Repeat("c", 32), active: map[string]*binding{}}
	srv := httptest.NewUnstartedServer(m)
	t.Cleanup(srv.Close)
	m.listen = netip.MustParseAddrPort(srv.Listener.Addr().String())
	srv.Start()
	t.Cleanup(m.Close)
	return m, srv
}
func TestDisconnectEndsLease(t *testing.T) {
	m, srv := leaseFixture(t)
	call := func(op string) *http.Response {
		req, err := http.NewRequestWithContext(t.Context(), "POST", srv.URL+"/"+op+"/db", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+m.control)
		res, err := srv.Client().Do(req)
		if err != nil || res.StatusCode != 200 {
			t.Fatal("control", err)
		}
		return res
	}
	lease := call("lease")
	defer lease.Body.Close()
	call("disconnect").Body.Close()
	call("connect").Body.Close()
	done := make(chan struct{})
	go func() { io.Copy(io.Discard, lease.Body); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("control stream outlived disconnected binding")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active["db"] == nil {
		t.Fatal("replacement listener lost")
	}
}

func TestAbandonedLease(t *testing.T) {
	m, _ := leaseFixture(t)
	c, e := net.Dial("tcp4", m.listen.String())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	io.WriteString(c, "POST /lease/db HTTP/1.1\r\nHost: "+m.listen.String()+"\r\nAuthorization: Bearer "+m.control+"\r\n\r\n")
	r, e := http.ReadResponse(bufio.NewReader(c), nil)
	if e != nil || r.StatusCode != 200 {
		t.Fatal("lease response", e)
	}
	// Any further input invalidates the single-request lease.
	io.WriteString(c, "X")
	defer func() { c.Close(); r.Body.Close() }()
	deadline := time.Now().Add(time.Second)
	for {
		m.mu.Lock()
		active := len(m.active) > 0
		m.mu.Unlock()
		if !active {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("abandoned lease retained listener")
		}
		time.Sleep(time.Millisecond)
	}
}
