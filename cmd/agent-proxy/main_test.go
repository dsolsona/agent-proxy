package main

import (
	"log/slog"
	"net"
	"os"
	"strings"
	"testing"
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
