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

func TestSchemaBoundaries(t *testing.T) {
	base := combined(t) + extraModes
	for _, pair := range [][2]string{
		{"version: 2", "version: 2.9"}, {"[443]", "[443.7]"}, {"first: 15432", "first: 15432.5"}, {"app_id: 123456", "app_id: 1.5"},
		{"token: {env: CLOUD_TOKEN}", "token: {env: CLOUD_TOKEN}\n  refresh: ''"},
		{"env: CLOUD_TOKEN", "env: true"}, {"client: client.pem", "client: ./kube.pem"},
	} {
		t.Run(pair[1], func(t *testing.T) { reject(t, strings.Replace(base, pair[0], pair[1], 1)) })
	}
	cloud, err := os.ReadFile("../../examples/cloud.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{string(cloud) + "http: {}\n", strings.Replace(string(cloud), "token: .local/token", "!!binary dG9rZW4=: {env: EXAMPLE}", 1)} {
		t.Run("legacy", func(t *testing.T) { reject(t, bad) })
	}
}
func TestLegacyAlternatives(t *testing.T) {
	for _, tc := range []struct{ file, from, to string }{
		{"cloud", "token: .local/token", "token: ''\n  refresh: /opt/refresh"},
		{"postgres", "secret: .local/upstream", "secret: ''\n      env: DB_PASS"},
		{"postgres", "secret: .local/upstream", "secret: .local/upstream\n      env: ''"},
		{"postgres", "role: reader\n      database: app", "role: &name reader\n      database: *name"},
	} {
		b, err := os.ReadFile("../../examples/" + tc.file + ".yaml")
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := Read(strings.NewReader(strings.Replace(string(b), tc.from, tc.to, 1)))
		if err != nil {
			t.Errorf("%s: %v", tc.to, err)
			continue
		}
		if cfg.Cloud != nil && cfg.Cloud.Refresh != "/opt/refresh" {
			t.Fatal("lost refresh")
		}
		if cfg.Postgres != nil {
			r := cfg.Postgres.Resources["staging"]
			if strings.Contains(tc.to, "DB_PASS") {
				if r.Secret.Env != "DB_PASS" || r.LegacyFile {
					t.Fatal("lost env")
				}
			} else if r.Secret.File != ".local/upstream" || !r.LegacyFile {
				t.Fatal("lost file")
			}
		}
	}
}

func TestMinimal(t *testing.T) {
	b, err := os.ReadFile("../../examples/minimal.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	modes, err := ReadDaemon(strings.NewReader(doc))
	if err != nil || len(modes) != 6 {
		t.Fatal(err)
	}
	for i, p := range []uint16{3128, 3130, 3131, 3132, 3133, 3134} {
		c := modes[i]
		if c.Listen.Port() != p || c.Listen.Addr() != c.Peer || !c.Peer.IsLoopback() {
			t.Fatal("defaults")
		}
	}
	var result strings.Builder
	if err := Show(&result, modes); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"CLOUD_TOKEN", "app.key", "agent-proxy", "CLUSTER_TOKEN"} {
		if strings.Contains(result.String(), s) {
			t.Fatal("secret reference disclosed")
		}
	}
	for _, s := range []string{"local_port: 15432", "port: 5432", "443", "80", "[redacted]"} {
		if !strings.Contains(result.String(), s) {
			t.Error(s)
		}
	}
	for _, pair := range [][2]string{{"version: 3", "version: 2"}, {"mode: allowlist", "ports: []\n  mode: allowlist"}, {"cloud:", "cloud:\n  listen: 127.0.0.1:3128"}, {"cloud:", "cloud:\n  cert: foo"}, {"connections:", "first: 2000\n  connections:"}, {"host: db.example.org", "host: 169.254.169.254"}, {"host: db.example.org", "host: 127.1"}, {"database: app", "port: 0\n      database: app"}, {"database: app", "local_port: 3131\n      database: app"}, {"database: app", "ca: ''\n      database: app"}, {"permissions: {contents: read}", "permissions: {}"}} {
		reject(t, strings.Replace(doc, pair[0], pair[1], 1))
	}
}

func TestV3Overrides(t *testing.T) {
	doc := `version: 3
http:
  listen: 10.1.2.3:10000
  peer: 10.1.2.4
  mode: allowlist
  allow: [example.org]
  ports: [8443]
postgres:
  connections:
    z: {host: db.example.org, user: reader, database: app, password: {env: Z}, port: 6432, ca: private.pem}
    beta: {host: 10.2.3.4, user: reader, database: app, password: {env: B}, local_port: 15432}
    alpha: {host: 10.2.3.5, user: reader, database: app, password: {env: A}}
`
	modes, e := ReadDaemon(strings.NewReader(doc))
	if e != nil {
		t.Fatal(e)
	}
	if modes[0].Listen.String() != "10.1.2.3:10000" || modes[0].Peer.String() != "10.1.2.4" || modes[0].HTTP.Allows("example.org", 443) || !modes[0].HTTP.Allows("example.org", 8443) {
		t.Fatal("lost explicit policy")
	}
	r := modes[1].Postgres.Resources
	if r["beta"].Port != 15432 || r["alpha"].Port != 15433 || r["z"].Port != 15434 || r["z"].UpstreamPort != 6432 || r["z"].SystemRoots || r["z"].CA != "private.pem" || r["z"].Excluded != modes[0].Listen {
		t.Fatal("allocation or upstream settings")
	}
}

func TestStrictV3Scalars(t *testing.T) {
	b, err := os.ReadFile("../../examples/minimal.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range [][2]string{
		{"user: reader", "user: true"},
		{"database: app", "database: 42"},
		{"account: db", "account: false"},
		{"host: db.example.org", "host: db.example.org\n      always: yes"},
		{"app_id: 123456", "app_id: 0123"},
		{"mode: allowlist", "mode: allowlist\n  ports: [010]"},
	} {
		t.Run(tc[1], func(t *testing.T) { reject(t, strings.Replace(string(b), tc[0], tc[1], 1)) })
	}
}

func TestAutomaticPortsAvoidExplicitEndpoints(t *testing.T) {
	doc := `version: 3
http: {mode: allow_all, listen: 127.0.0.1:15432}
postgres:
  connections:
    db: {host: 127.0.0.1, port: 15433, user: reader, database: app, password: {env: TEST_DB}}
`
	modes, err := ReadDaemon(strings.NewReader(doc))
	if err != nil || modes[1].Postgres.Resources["db"].Port != 15434 {
		t.Fatal("automatic port collision", err)
	}
	reject(t, strings.Replace(doc, "port: 15433", "port: 15433, local_port: 15432", 1))
}

func TestV3UnmanagedWithoutHome(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	for _, doc := range []string{
		"http: {mode: allow_all}",
		"mcp: {token: {env: LOCAL}, servers: {docs: {address: '127.0.0.1:8101', tools: [lookup]}}}",
	} {
		if _, err := ReadDaemon(strings.NewReader("version: 3\n" + doc)); err != nil {
			t.Error(err)
		}
	}
	reject(t, "version: 3\ncloud: {token: {env: TOKEN}}")
}
