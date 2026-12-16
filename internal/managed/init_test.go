package managed

import (
	"os"
	"os/exec"
	"testing"
)

func TestRollback(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	policy := dir + "/config"
	if err := os.WriteFile(policy, []byte(`version: 3
cloud:
  token: {env: UNUSED}
mcp:
  token: {file: missing}
  servers:
    docs: {address: 127.0.0.1:8101, tools: [lookup]}
`), 0600); err != nil {
		t.Fatal(err)
	}
	if Init(t.Context(), policy, false, "") == nil {
		t.Fatal("missing explicit override accepted")
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatal("partial state left behind")
	}
	other := t.TempDir()
	if err = os.Symlink(other, dir+"/agent-proxy"); err != nil {
		t.Fatal(err)
	}
	if Init(t.Context(), policy, false, "") == nil {
		t.Fatal("accepted symlink")
	}
	files, err = os.ReadDir(other)
	if err != nil || len(files) != 0 {
		t.Fatal("modified unrelated state")
	}
}

func TestRejectHostSecretAliases(t *testing.T) {
	for _, method := range []string{"symlink", "hardlink", "client-key", "github-token"} {
		t.Run(method, func(t *testing.T) {
			d := t.TempDir()
			t.Chdir(d)
			t.Setenv("XDG_CONFIG_HOME", d)
			clientKey := ""
			write := func(path string, b []byte) {
				if err := os.WriteFile(path, b, 0600); err != nil {
					t.Fatal(err)
				}
			}
			doc := `version: 3
cloud:
  token: {file: host}
  password: {file: local}
`
			write("host", []byte(random()))
			switch method {
			case "symlink":
				if err := os.Symlink("host", "local"); err != nil {
					t.Fatal(err)
				}
			case "github-token":
				doc = `version: 3
github:
  auth: {token: {file: host}}
  repositories: [demo/project]
  client_token: {file: local}
`
				fallthrough
			case "hardlink":
				if err := os.Link("host", "local"); err != nil {
					t.Fatal(err)
				}
			case "client-key":
				cmd := exec.CommandContext(t.Context(), "openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1", "-subj", "/CN=fixture", "-addext", "basicConstraints=CA:FALSE", "-addext", "extendedKeyUsage=clientAuth", "-out", "client.pem", "-keyout", "host.key")
				if err := cmd.Run(); err != nil {
					t.Fatal(err)
				}
				clientKey = "host.key"
				doc = `version: 3
kube:
  client: client.pem
  context: staging
  server: 127.0.0.1:6443
  ca: ca.pem
  token: {env: TEST_KUBE}
github:
  app_id: 1
  installation_id: 2
  repositories: [demo/project]
  permissions: {contents: read}
  private_key: {file: host.key}
`
			}
			write("policy", []byte(doc))
			if Init(t.Context(), "policy", false, clientKey) == nil {
				t.Fatal("host credential copied to client state")
			}
		})
	}
}

func TestInitRejectsWritableParent(t *testing.T) {
	d := t.TempDir()
	if err := os.Chmod(d, 0777); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", d)
	if err := os.WriteFile(d+"/config", []byte("version: 3\nhttp: {mode: allow_all}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if Init(t.Context(), d+"/config", false, "") == nil {
		t.Fatal("accepted replaceable state directory")
	}
}

func TestRejectStoredGitHubLoginAsClientSecret(t *testing.T) {
	for _, location := range []string{"HOME", "XDG_CONFIG_HOME", "GH_CONFIG_DIR"} {
		t.Run(location, func(t *testing.T) {
			d := t.TempDir()
			t.Chdir(d)
			t.Setenv("HOME", d)
			t.Setenv("XDG_CONFIG_HOME", "")
			t.Setenv("GH_CONFIG_DIR", "")
			t.Setenv("XDG_RUNTIME_DIR", d)
			t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+d+"/missing")
			dir := d + "/.config/gh"
			if location == "XDG_CONFIG_HOME" {
				t.Setenv(location, d)
				dir = d + "/gh"
			}
			if location == "GH_CONFIG_DIR" {
				dir = d + "/custom"
				t.Setenv(location, dir)
			}
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dir+"/hosts.yml", []byte(`{"github.com":{"user":"fixture","oauth_token":"synthetic-disposable-example"}}`), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(dir+"/hosts.yml", "local"); err != nil {
				t.Fatal(err)
			}
			policy := `version: 3
github: {auth: gh, repositories: [demo/project]}
mcp:
  token: {file: local}
  servers: {docs: {address: 127.0.0.1:8101, tools: [lookup]}}
`
			if err := os.WriteFile("policy", []byte(policy), 0600); err != nil {
				t.Fatal(err)
			}
			if Init(t.Context(), "policy", false, "") == nil {
				t.Fatal("provisioned host login")
			}
		})
	}
}
