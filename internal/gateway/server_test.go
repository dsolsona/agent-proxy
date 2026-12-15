package gateway

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"agent-proxy/internal/config"
	"agent-proxy/internal/intercept"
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
		var occupied net.Listener
		if busy {
			l, err := net.Listen("tcp4", c[2].Listen.String())
			if err != nil {
				t.Fatal(err)
			}
			occupied = l
		} else {
			c[2].MCP = &config.MCP{Token: config.SecretSource{File: t.TempDir() + "/missing"}}
		}
		listen := func(network, addr string) (net.Listener, error) {
			if !busy {
				t.Fatal("bound before all constructors succeeded")
			}
			if addr == c[2].Listen.String() {
				// Queue a real request while the final bind is still pending.
				conn, err := net.DialTimeout("tcp4", c[0].Listen.String(), time.Second)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(100 * time.Millisecond))
				io.WriteString(conn, "GET http://denied.invalid/ HTTP/1.1\r\nHost: denied.invalid\r\n\r\n")
				if _, err = conn.Read(make([]byte, 1)); !os.IsTimeout(err) {
					t.Fatal("early HTTP response", err)
				}
			}
			return net.Listen(network, addr)
		}
		if err := supervise(t.Context(), c[:3], slog.New(slog.NewTextHandler(&logs, nil)), listen, nil, nil); err == nil || strings.Contains(logs.String(), "ready") || strings.Contains(logs.String(), "allow") {
			t.Fatal(err, logs.String())
		}
		if occupied != nil {
			occupied.Close()
		}
		for _, i := range []int{0, 1, 2, 3} {
			rebind(t, c[i].Listen)
		}
	}
}

func TestCancelDuringBind(t *testing.T) {
	modes := reserve(t, 2)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var logs bytes.Buffer
	listen := func(network, addr string) (net.Listener, error) {
		if addr != modes[0].Listen.String() {
			t.Fatal("continued binding after cancellation")
		}
		l, err := net.Listen(network, addr)
		if err != nil {
			t.Fatal(err)
		}
		cancel()
		return l, nil
	}
	if err := supervise(ctx, modes, slog.New(slog.NewTextHandler(&logs, nil)), listen, nil, nil); err != nil || strings.Contains(logs.String(), "ready") {
		t.Fatal(err, logs.String())
	}
	rebind(t, modes[0].Listen)
}

func TestShutdown(t *testing.T) {
	for _, fail := range []bool{true, false} {
		modes := reserve(t, 2)
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		bound := make(chan net.Listener, 2)
		listen := func(network, addr string) (net.Listener, error) {
			l, e := net.Listen(network, addr)
			bound <- l
			return l, e
		}
		done := make(chan error, 1)
		go func() { done <- supervise(ctx, modes, slog.Default(), listen, nil, nil) }()
		l := <-bound
		<-bound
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
		rebind(t, modes[1].Listen)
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

type grantTransport struct{ t *testing.T }

func (g grantTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	code := 200
	var body string
	switch r.Method + " " + r.URL.Path {
	case "POST /app/installations/2/access_tokens":
		code = 201
		body = fmt.Sprintf(`{"token":"synthetic","expires_at":%q,"permissions":{"contents":"read"}}`, time.Now().Add(time.Hour).Format(time.RFC3339))
	case "GET /installation/repositories":
		body = `{"total_count":1,"repositories":[{"id":3,"node_id":"id","full_name":"demo/project"}]}`
	default:
		g.t.Error("unexpected external request")
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
}

type readyLog chan struct{}

func (l readyLog) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(`"msg":"ready"`)) {
		close(l)
	}
	return len(p), nil
}

func TestAllListeners(t *testing.T) { allListeners(t, nil, nil) }

func allListeners(t *testing.T, prepare func(string) string, rotate func()) {
	dir := t.TempDir()
	issue := func(name, usage, san string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-days", "1", "-subj", "/CN="+name, "-addext", "basicConstraints=CA:FALSE", "-addext", "extendedKeyUsage="+usage, "-addext", "subjectAltName="+san, "-keyout", dir+"/"+name+".key", "-out", dir+"/"+name+".pem")
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	}
	issue("cloud", "serverAuth", "DNS:compute.googleapis.com,DNS:storage.googleapis.com,DNS:cloudresourcemanager.googleapis.com,DNS:servicenetworking.googleapis.com")
	issue("github", "serverAuth", "DNS:github.com,DNS:api.github.com")
	issue("kube", "serverAuth", "IP:127.0.0.1")
	issue("client", "clientAuth", "IP:127.0.0.1")
	if err := exec.CommandContext(t.Context(), "openssl", "genrsa", "-out", dir+"/app", "2048").Run(); err != nil {
		t.Fatal(err)
	}
	disconnected := make(chan struct{})
	cluster := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer upstream" || r.Header.Get("Upgrade") != "websocket" {
			t.Error("unexpected cluster request")
			w.WriteHeader(403)
			return
		}
		raw, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer raw.Close()
		defer close(disconnected)
		io.WriteString(raw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		io.Copy(io.Discard, raw)
	}))
	defer cluster.Close()
	if err := os.WriteFile(dir+"/ca", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cluster.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	ports := reserve(t, 7)
	t.Chdir(dir)
	cloudPass, githubPass := strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	control, token := strings.Repeat("c", 32), strings.Repeat("m", 32)
	t.Setenv("LOCAL_CLOUD", cloudPass)
	t.Setenv("LOCAL_GITHUB", githubPass)
	t.Setenv("LOCAL_KUBE", "upstream")
	t.Setenv("CTL", control)
	t.Setenv("LOCAL_PASS", strings.Repeat("p", 32))
	t.Setenv("LOCAL_MCP", token)
	yaml := fmt.Sprintf(`version: 2
worker: test
http:
  listen: %s
  peer: 127.0.0.1
  mode: allowlist
  ports: [443]
  allow: [example.invalid]
cloud:
  listen: %s
  peer: 127.0.0.1
  cert: cloud.pem
  key: {file: cloud.key}
  password: {env: LOCAL_CLOUD}
  token: {file: missing}
kube:
  listen: %s
  peer: 127.0.0.1
  cert: kube.pem
  key: {file: kube.key}
  client: client.pem
  context: test
  server: %s
  ca: ca
  token: {env: LOCAL_KUBE}
postgres:
  listen: %s
  peer: 127.0.0.1
  control: {env: CTL}
  password: {env: LOCAL_PASS}
  resources:
    db:
      server: 127.0.0.1:5432
      ca: ca
      database: app
      role: reader
      secret: {file: db.password}
      always: true
      port: %d
mcp:
  listen: %s
  peer: 127.0.0.1
  token: {env: LOCAL_MCP}
  servers:
    docs: {address: 127.0.0.1:8101, tools: [lookup]}
github:
  listen: %s
  peer: 127.0.0.1
  cert: github.pem
  key: {file: github.key}
  client_token: {env: LOCAL_GITHUB}
  app_id: 1
  installation_id: 2
  private_key: {file: app}
  repositories: [demo/project]
  permissions: {contents: read}
`, ports[0].Listen, ports[1].Listen, ports[2].Listen, cluster.Listener.Addr(), ports[3].Listen, ports[6].Listen.Port(), ports[4].Listen, ports[5].Listen)
	if prepare != nil {
		yaml = prepare(yaml)
	}
	modes, err := config.ReadDaemon(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	ready := make(readyLog)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- supervise(ctx, modes, slog.New(slog.NewJSONHandler(ready, nil)), net.Listen, grantTransport{t}, nil)
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatal("startup", err)
	}
	if rotate != nil {
		rotate()
	}
	request := func(i int, host, password string, want int) net.Conn {
		t.Helper()
		c, err := net.DialTimeout("tcp4", modes[i].Listen.String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		c.SetDeadline(time.Now().Add(5 * time.Second))
		fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Authorization: %s\r\n\r\n", host, host, intercept.Authorization(password))
		res, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: "CONNECT"})
		if err != nil || res.StatusCode != want {
			t.Fatalf("listener %d: %v %v", i, res, err)
		}
		if want != 200 {
			c.Close()
		}
		return c
	}
	request(0, "github.com:443", githubPass, 403)
	request(1, "compute.googleapis.com:443", githubPass, 407)
	request(5, "github.com:443", cloudPass, 407)
	request(1, "github.com:443", cloudPass, 403)
	request(5, "compute.googleapis.com:443", githubPass, 403)
	request(3, "github.com:443", githubPass, 403)
	request(4, "github.com:443", githubPass, 403)
	request(1, "compute.googleapis.com:443", cloudPass, 200)
	request(5, "github.com:443", githubPass, 200)
	for _, tc := range []struct {
		i                      int
		name, host, pass, line string
		want                   int
	}{
		{1, "cloud", "compute.googleapis.com", cloudPass, "GET /", 502},
		{5, "github", "github.com", githubPass, "GET /", 403},
		{5, "github", "github.com", githubPass, "OPTIONS *", 403},
	} {
		raw := request(tc.i, tc.host+":443", tc.pass, 200)
		pool := x509.NewCertPool()
		cert, err := os.ReadFile(tc.name + ".pem")
		if err != nil || !pool.AppendCertsFromPEM(cert) {
			t.Fatal("certificate")
		}
		conn := tls.Client(raw, &tls.Config{RootCAs: pool, ServerName: tc.host})
		if _, err = fmt.Fprintf(conn, "%s HTTP/1.1\r\nHost: %s\r\n\r\n", tc.line, tc.host); err != nil {
			t.Fatal(err)
		}
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil || resp.StatusCode != tc.want {
			t.Fatalf("%s: %v %v", tc.name, resp, err)
		}
		resp.Body.Close()
		conn.Close()
	}
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 2 * time.Second}
	for _, tc := range []struct {
		i                            int
		path, valid, wrong, contains string
	}{
		{3, "/connections", control, token, ports[6].Listen.String()},
		{4, "/mcp", token, control, "protocolVersion"},
	} {
		for _, which := range []string{"valid", "swapped", "duplicate", "origin"} {
			req, err := http.NewRequest("POST", "http://"+modes[tc.i].Listen.String()+tc.path, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+tc.valid)
			want := 403
			switch which {
			case "valid":
				want = 200
			case "swapped":
				req.Header.Set("Authorization", "Bearer "+tc.wrong)
			case "duplicate":
				req.Header.Add("Authorization", "Bearer "+tc.wrong)
			case "origin":
				req.Header["Origin"] = []string{"", "untrusted"}
			}
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil || res.StatusCode != want || want == 200 && !strings.Contains(string(body), tc.contains) {
				t.Errorf("%s %s: %d %v", tc.path, which, res.StatusCode, err)
			}
		}
	}
	for _, i := range []int{1, 5} {
		c, err := net.DialTimeout("tcp4", modes[i].Listen.String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(time.Second))
		io.WriteString(c, "OPTIONS * HTTP/1.1\r\nHost: local\r\nConnection: close\r\n\r\n")
		res, err := http.ReadResponse(bufio.NewReader(c), nil)
		c.Close()
		if err != nil || res.StatusCode != 407 {
			t.Errorf("OPTIONS listener %d: %v %v", i, res, err)
		}
	}
	roots := x509.NewCertPool()
	data, err := os.ReadFile(dir + "/kube.pem")
	if err != nil || !roots.AppendCertsFromPEM(data) {
		t.Fatal("kube CA")
	}
	cfg := &tls.Config{RootCAs: roots, ServerName: "127.0.0.1"}
	addr := modes[2].Listen.String()
	denied := http.Client{Transport: &http.Transport{TLSClientConfig: cfg}, Timeout: 2 * time.Second}
	if resp, err := denied.Get("https://" + addr); err == nil {
		resp.Body.Close()
		t.Fatal("missing cert accepted")
	}
	pair, err := tls.LoadX509KeyPair(dir+"/client.pem", dir+"/client.key")
	if err != nil {
		t.Fatal(err)
	}
	cfg = cfg.Clone()
	cfg.Certificates = []tls.Certificate{pair}
	ws, err := tls.DialWithDialer(&net.Dialer{Timeout: 2 * time.Second}, "tcp4", addr, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ws.SetDeadline(time.Now().Add(4 * time.Second))
	fmt.Fprintf(ws, "GET /stream HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Protocol: v5.channel.k8s.io\r\n\r\n", addr)
	resp, err := http.ReadResponse(bufio.NewReader(ws), nil)
	if err != nil || resp.StatusCode != 101 {
		t.Fatal("upgrade failed", err, resp)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("shutdown timeout")
	}
	select {
	case <-disconnected:
	case <-time.After(time.Second):
		t.Fatal("upstream still open")
	}
	for _, c := range ports {
		rebind(t, c.Listen)
	}
}

// A peer that stops reading after an upgrade must not hold up other listeners.
func TestShutdownStalledTLS(t *testing.T) {
	cert := httptest.NewTLSServer(nil)
	defer cert.Close()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	server := tls.Server(a, cert.TLS)
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	client := tls.Client(b, &tls.Config{RootCAs: roots, ServerName: "127.0.0.1"})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- server.HandshakeContext(ctx) }()
	if err := client.HandshakeContext(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	c := connections{hijacked: map[net.Conn]bool{server: true}}
	done := make(chan struct{})
	go func() { c.stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		b.Close()
		<-done
		t.Fatal("shutdown blocked on TLS close notification")
	}
}
