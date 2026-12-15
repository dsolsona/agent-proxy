package config

import (
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

func TestStrictConfig(t *testing.T) {
	data, err := os.ReadFile("../../examples/local.yaml")
	if err != nil {
		t.Fatal(err)
	}
	input := string(data)
	if _, err := Read(strings.NewReader(input)); err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{{"version: 1", "version: 2"}, {"ports:", "prot: "}, {"80,", "0,"}, {"127.0.0.1", "0.0.0.0"}, {"allowlist", "allow_all"}, {"example.com", "*example.com"}, {"worker:", "worker: x\nworker:"}, {"worker:", "---\nworker:"}} {
		if _, err := Read(strings.NewReader(strings.Replace(input, change[0], change[1], 1))); err == nil {
			t.Errorf("accepted %v", change)
		}
	}
}

func TestPolicy(t *testing.T) {
	p := Policy{Mode: "allowlist", Ports: []uint16{443}, Allow: []string{"*.example.org"}, Deny: []string{"bad.example.org"}, Block: []netip.Prefix{netip.MustParsePrefix("8.8.8.0/24")}}
	for name, ok := range map[string]bool{"a.b.example.org": true, "bad.example.org": false, "example.org": false, "fakeexample.org": false, ".example.org": false} {
		if p.Allows(name, 443) != ok || p.Allows(name, 22) {
			t.Error(name)
		}
	}
	p.Mode = "denylist"
	if !p.Allows("other.org", 443) || p.Allows("bad.example.org", 443) {
		t.Fatal("denylist")
	}
	for _, s := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "100.64.0.1", "8.8.8.8", "::ffff:127.0.0.1", "::1", "224.0.0.1", "240.0.0.1"} {
		if p.Public(netip.MustParseAddr(s)) {
			t.Error(s)
		}
	}
}

func TestDedicated(t *testing.T) {
	for _, file := range []string{"cloud", "kube"} {
		data, err := os.ReadFile("../../examples/" + file + ".yaml")
		if err != nil {
			t.Fatal(err)
		}
		for _, extra := range []string{"http: {mode: allow_all, ports: [443]}", "  unexpected: true", "  token: duplicated"} {
			if _, err := Read(strings.NewReader(string(data) + extra)); err == nil {
				t.Fatal(extra)
			}
		}
	}
}

func TestPostgres(t *testing.T) {
	data, err := os.ReadFile("../../examples/postgres.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Read(strings.NewReader(string(data)))
	if err != nil || c.Postgres.Idle != 15*time.Minute {
		t.Fatal(err)
	}
	for _, extra := range []string{"      env: DB_PASSWORD", "      nonsense: yes", "  idle: -1s", "  resources: {}", "cloud: {}"} {
		if _, err := Read(strings.NewReader(string(data) + extra)); err == nil {
			t.Fatal(extra)
		}
	}
}

func TestMCP(t *testing.T) {
	data, err := os.ReadFile("../../examples/mcp.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for from, to := range map[string]string{"docs:": "bad__name:", "[lookup]": "[lookup,lookup]", ":8101": ":3133", "127.0.0.1:8101": "10.0.0.1:8101", "tools:": "other:"} {
		if _, err := Read(strings.NewReader(strings.Replace(string(data), from, to, 1))); err == nil {
			t.Fatal(to)
		}
	}
}

func TestReservedPostgresPorts(t *testing.T) {
	data, err := os.ReadFile("../../examples/postgres.yaml")
	if err != nil {
		t.Fatal(err)
	}
	base := string(data)
	_, resource, _ := strings.Cut(base, "    staging:")
	input := base + "    reporting:" + resource
	for _, bad := range []string{
		strings.Replace(input, "15439", "15432", 1),
		strings.Replace(base, "secret: .local/upstream", "env: PGPASSWORD", 1),
		strings.Replace(base, "secret: .local/upstream", "env: BAD NAME", 1),
	} {
		if _, err := Read(strings.NewReader(bad)); err == nil {
			t.Error("accepted unusable policy")
		}
	}
	for range 10 {
		cfg, err := Read(strings.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Postgres.Resources["reporting"].Port != 15432 || cfg.Postgres.Resources["staging"].Port != 15433 {
			t.Fatal("missing stable assignment")
		}
	}
}

func TestRequireLocalCredentials(t *testing.T) {
	for _, file := range []string{"kube", "cloud"} {
		data, err := os.ReadFile("../../examples/" + file + ".yaml")
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			if !strings.HasPrefix(line, "  ") {
				continue
			}
			key, _, _ := strings.Cut(strings.TrimSpace(line), ":")
			switch key {
			case "cert", "key", "client", "password":
				if _, err := Read(strings.NewReader(strings.Replace(string(data), line, "", 1))); err == nil {
					t.Errorf("%s accepted missing %s", file, key)
				}
			}
		}
	}
}
