package main

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgproto3"
)

func TestCombinedOffline(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	b, err := os.ReadFile("../../examples/combined.yaml")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	input := strings.Replace(string(b), "127.0.0.1:3128", l.Addr().String(), 1)
	var out strings.Builder
	call := func(cmd string) error {
		t.Helper()
		out.Reset()
		if err := os.WriteFile("config.yaml", []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		return run([]string{cmd}, slog.Default(), &out)
	}
	if err := call("check"); err != nil {
		t.Fatal(err)
	}
	if err := call("kubeconfig"); err == nil {
		t.Fatal("missing kube accepted")
	}
	input += `
kube:
  listen: 127.0.0.1:3131
  peer: 127.0.0.1
  context: dev
  cert: missing
  key: {env: KUBE_KEY}
  token: {env: SENTINEL}
  client: client.pem
  server: 127.0.0.1:6443
  ca: cluster.pem
`
	if err := call("kubeconfig"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "server: https://127.0.0.1:3131") {
		t.Fatal("wrong endpoint")
	}
	for _, s := range []string{"SENTINEL", "github", "postgres", "token", "KUBE_KEY", "cluster.pem"} {
		if strings.Contains(out.String(), s) {
			t.Fatal("unrelated config exposed")
		}
	}
}

func TestCombinedProcess(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	if b, err := exec.CommandContext(ctx, "go", "build", "-o", dir+"/", ".", "../ap").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, b)
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			Method string `json:"method"`
		}
		if json.UnmarshalRead(r.Body, &msg) != nil || r.Header.Get("Authorization") != "" {
			t.Error("unexpected backend request")
			return
		}
		switch msg.Method {
		case "initialize":
			io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`)
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/list":
			io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"lookup"},{"name":"hidden"}]}}`)
		default:
			t.Error("unexpected method")
		}
	}))
	defer backend.Close()
	var sockets []net.Listener
	for range 4 {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		sockets = append(sockets, l)
	}
	web, mcp, control := sockets[0].Addr().String(), sockets[1].Addr().String(), sockets[2].Addr().String()
	port := fmt.Sprint(sockets[3].Addr().(*net.TCPAddr).Port)
	input := fmt.Sprintf(`version: 2
worker: disposable
http:
  listen: %s
  peer: 127.0.0.1
  mode: allowlist
  ports: [443]
  allow: [example.invalid]
mcp:
  listen: %s
  peer: 127.0.0.1
  token: {env: MCP_CLIENT}
  servers: {docs: {address: %s, tools: [lookup]}}
postgres:
  listen: %s
  peer: 127.0.0.1
  control: {file: control}
  password: {env: DB_CLIENT}
  resources:
    staging: {port: %s, server: 127.0.0.1:5432, ca: missing, role: reader, database: app, secret: {env: UNSET}}
`, web, mcp, backend.Listener.Addr(), control, port)
	token := strings.Repeat("m", 32)
	for name, value := range map[string]string{"config.yaml": input, "control": strings.Repeat("c", 32)} {
		if err := os.WriteFile(dir+"/"+name, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, l := range sockets {
		l.Close()
	}
	cmd := exec.CommandContext(ctx, dir+"/agent-proxy", "serve", "-config", "config.yaml")
	cmd.Dir = dir
	cmd.Env = []string{"MCP_CLIENT=" + token, "DB_CLIENT=" + strings.Repeat("p", 32)}
	logs, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	scanner := bufio.NewScanner(logs)
	if !scanner.Scan() || !strings.Contains(scanner.Text(), `"msg":"ready"`) {
		t.Fatal("no readiness", scanner.Text())
	}
	client := http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: web})}, Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	res, err := client.Get("http://denied.invalid/")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatal(res.StatusCode)
	}
	client.Transport = &http.Transport{DisableKeepAlives: true}
	for _, addr := range []string{control + "/connections", mcp + "/mcp"} {
		req, err := http.NewRequestWithContext(ctx, "POST", "http://"+addr, strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"tools/list"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(addr, control) {
			if resp.StatusCode != 403 {
				t.Fatal("MCP token accepted by control")
			}
		} else if resp.StatusCode != 200 || !strings.Contains(string(b), "docs__lookup") || strings.Contains(string(b), "hidden") {
			t.Fatal("unexpected tools", string(b))
		}
	}
	ap := func(want string, args ...string) {
		t.Helper()
		c := exec.CommandContext(ctx, dir+"/ap", args...)
		c.Env = []string{"AP_CONTROL=" + control, "AP_TOKEN=" + dir + "/control"}
		b, err := c.CombinedOutput()
		if err != nil || strings.TrimSpace(string(b)) != want {
			t.Fatalf("ap %s: %v %s", args, err, b)
		}
	}
	ap(port, "connect", "staging")
	ap("staging 127.0.0.1:"+port, "connections")
	ap("", "disconnect", "staging")
	ap("", "connections")
	ap(port, "connect", "staging")
	// A TCP handshake alone can sit in the accept queue. Wait for a real
	// password challenge to prove that shutdown interrupts a running session.
	start := func(ip string) (net.Conn, error) {
		t.Helper()
		dial := net.Dialer{Timeout: time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP(ip)}}
		c, err := dial.DialContext(ctx, "tcp4", "127.0.0.1:"+port)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		c.SetDeadline(time.Now().Add(2 * time.Second))
		f := pgproto3.NewFrontend(c, c)
		f.Send(&pgproto3.StartupMessage{ProtocolVersion: pgproto3.ProtocolVersion30, Parameters: map[string]string{"user": "reader", "database": "app"}})
		if err := f.Flush(); err != nil {
			return c, err
		}
		msg, err := f.Receive()
		if err == nil {
			if _, ok := msg.(*pgproto3.AuthenticationCleartextPassword); !ok {
				t.Fatalf("unexpected startup response %T", msg)
			}
		}
		return c, err
	}
	if _, err := start("127.0.0.2"); err == nil || os.IsTimeout(err) {
		t.Error("unassigned peer reached data authentication")
	}
	conn, err := start("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	for scanner.Scan() {
		if strings.Contains(scanner.Text(), token) {
			t.Fatal("token logged")
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := conn.Read(make([]byte, 1)); err == nil || os.IsTimeout(err) {
		t.Fatal("session still open")
	}
	for _, l := range sockets {
		again, err := net.Listen("tcp4", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		again.Close()
	}
}
