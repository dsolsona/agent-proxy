package config

import (
	"os"
	"strings"
	"testing"
)

func TestGitHub(t *testing.T) {
	data, err := os.ReadFile("../../examples/github.yaml")
	if err != nil {
		t.Fatal(err)
	}
	input := string(data)
	if _, err := Read(strings.NewReader(input)); err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{{"123456", "0"}, {"789012", "-1"}, {"contents: write", "actions: write"}, {"issues: read", "admin: read"}, {"issues: read", "issues: all"}, {"github:", "cloud: {}\ngithub:"}, {"github:", "http: {mode: allow_all}\ngithub:"}, {"127.0.0.1", "10.0.0.2"}, {"file:", "env: APP_KEY\n    file:"}, {"file: .local/github-app.pem", "env: 1BAD"}, {"file: .local/github-app.pem", "keyring: {}"}, {"client_token:", "bogus:"}, {"github-client", "github-server.key"}} {
		if _, err := Read(strings.NewReader(strings.Replace(input, change[0], change[1], 1))); err == nil {
			t.Error(change)
		}
	}
	for _, repo := range []string{"*", "a/a.git", "a/..", "a/b/c", "-a/b", "a/b%2f", "a/b\n    - A/B", "a/b\n    - c/b", "a/b\n" + strings.Repeat("    - a/b\n", 500)} {
		if _, err := Read(strings.NewReader(strings.Replace(input, "dsolsona/agent-proxy", repo, 1))); err == nil {
			t.Error("accepted invalid repository")
		}
	}
}

func TestPersonalGitHub(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	read := func(auth, extra string) (Config, error) {
		return Read(strings.NewReader("version: 3\ngithub:\n  repositories: [Demo/Project]\n  auth: " + auth + "\n  " + extra + "\n"))
	}
	for _, auth := range []string{"gh", "{token: {env: PRIVATE}}", "{token: {file: PRIVATE}}", "{token: {keyring: {service: agent-proxy, account: PRIVATE}}}", "{token: {aws_secrets_manager: {secret_id: PRIVATE, region: us-east-1}}}", "{token: {gcp_secret_manager: {project: example-dev, secret: PRIVATE, version: latest}}}"} {
		c, err := read(auth, "expected_account: PRIVATE")
		if err != nil {
			t.Fatal(auth, err)
		}
		var out strings.Builder
		if Show(&out, []Config{c}) != nil || strings.Contains(out.String(), "PRIVATE") || strings.Count(out.String(), ": read") != 3 || !strings.Contains(out.String(), "[redacted]") {
			t.Fatal("effective policy")
		}
	}
	for _, a := range []string{"token", "{}", "{gh: true}", "{token: inline}", "{token: {env: XYZ, file: ''}}", "{token: {env: XYZ}, gh: true}", "{token: {keyring: {service: x, account: y, other: z}}}", "{token: {env: true}}", "{token: {env: XYZ}, token: {env: ABC}}"} {
		if _, err := read(a, ""); err == nil {
			t.Error(a)
		}
	}
	for _, extra := range []string{"app_id: 0", "installation_id: 1", "private_key: {file: x}", "expected_account: ''", "expected_account: a/b", "permissions: {}", "permissions: {issues: write}", "permissions: {actions: read}", "permissions: {contents: read, contents: write}", "permissions: {contents: none}", "client_token: {env: UPSTREAM}"} {
		if _, err := read("{token: {env: UPSTREAM}}", extra); err == nil {
			t.Error(extra)
		}
	}
	for _, doc := range []string{"version: 3\ngithub: {auth: gh}", "version: 2\nworker: test\ngithub: {listen: '127.0.0.1:3134', peer: 127.0.0.1, cert: a, key: {file: b}, client_token: {file: c}, auth: gh, repositories: [demo/project]}"} {
		if _, err := Read(strings.NewReader(doc)); err == nil {
			t.Error(doc)
		}
	}
	c, err := read("gh", "permissions: {contents: write}")
	if err != nil || len(c.GitHub.Permissions) != 1 {
		t.Fatal("explicit permissions must replace defaults")
	}
}
