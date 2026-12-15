package config

import (
	"os"
	"strings"
	"testing"
)

func combined(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../examples/combined.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const extraModes = `
cloud:
  listen: 127.0.0.1:3130
  peer: 127.0.0.1
  cert: cloud.pem
  key: {file: cloud.key}
  token: {env: CLOUD_TOKEN}
  password: {env: LOCAL_CLOUD}
kube:
  listen: 127.0.0.1:3131
  peer: 127.0.0.1
  context: dev
  cert: kube.pem
  key: {env: KUBE_KEY}
  client: client.pem
  token: {env: KUBE_TOKEN}
  ca: cluster.pem
  server: 127.0.0.1:6443
mcp:
  listen: 127.0.0.1:3133
  peer: 127.0.0.1
  token: {env: LOCAL_MCP}
  servers: {docs: {address: 127.0.0.1:8101, tools: [lookup]}}
`

func reject(t *testing.T, input string) {
	t.Helper()
	if _, err := ReadDaemon(strings.NewReader(input)); err == nil || strings.Contains(err.Error(), "SENTINEL") {
		t.Fatalf("accepted or exposed invalid input: %v", err)
	}
}

func TestReadDaemon(t *testing.T) {
	for _, file := range []string{"local", "cloud", "kube", "mcp", "postgres", "github"} {
		b, err := os.ReadFile("../../examples/" + file + ".yaml")
		if err != nil {
			t.Fatal(err)
		}
		if modes, err := ReadDaemon(strings.NewReader(string(b))); err != nil || len(modes) != 1 {
			t.Fatal(file, err)
		}
	}
	base := combined(t)
	for n, input := range map[int]string{3: base, 6: base + extraModes} {
		modes, err := ReadDaemon(strings.NewReader(input))
		if err != nil || len(modes) != n || modes[0].HTTP.Mode == "" || modes[n-1].GitHub == nil {
			t.Fatal(n, err)
		}
	}
	for _, suffix := range []string{"---\n", "mcp: null", "unknown: SENTINEL", "http: {}", "listen: 127.0.0.1:1234", "worker: SENTINEL", "bad: ["} {
		reject(t, base+suffix)
	}
	reject(t, "version: 2\nworker: test")
	for _, pair := range [][2]string{{"version: 2", "version: 1"},
		{"app_id: 123456", "app_id: SENTINEL"},
		{"STAGING_PASSWORD", "PGSECRET"},
		{"env: STAGING_PASSWORD", "file: foo, env: ''"},
		{"env: STAGING_PASSWORD", "env: V, file: foo"},
		{"service: agent-proxy", "unexpected: SENTINEL"},
		{"role: reader", "role: reader, bad: SENTINEL"},
		{"{file: .local/control}", "SENTINEL"},
		{"127.0.0.1:3132", "10.0.0.1:3132"},
		{"env: STAGING_PASSWORD", "env: A, env: B"}} {
		reject(t, strings.Replace(base, pair[0], pair[1], 1))
	}
}

func TestCombinedConflicts(t *testing.T) {
	base := combined(t) + extraModes
	for _, pair := range [][2]string{{":3133", ":3128"},
		{":3130", ":15432"},
		{":6443", ":3134"},
		{":8101", ":15432"},
		{":5432", ":3131"},
		{"LOCAL_MCP", "LOCAL_CLOUD"},
		{"LOCAL_CLOUD", "KUBE_KEY"},
		{"client.pem", "./cloud.key"},
		{"env: STAGING_PASSWORD", "file: ./kube.pem"},
		{"LOCAL_MCP", "STAGING_PASSWORD"},
		{".local/github-client", ".local/../.local/control"},
		{"env: LOCAL_MCP", "keyring: {account: github-app, service: agent-proxy}"}} {
		t.Run(pair[0]+pair[1], func(t *testing.T) { reject(t, strings.Replace(base, pair[0], pair[1], 1)) })
	}
	if _, err := ReadDaemon(strings.NewReader(strings.Replace(base, "127.0.0.1:5432", "10.0.0.1:3131", 1))); err != nil {
		t.Fatal(err)
	}
}
