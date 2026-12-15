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
