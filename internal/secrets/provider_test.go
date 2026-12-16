package secrets

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json/v2"
	"encoding/pem"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"agent-proxy/internal/config"
)

func TestProvider(t *testing.T) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
	d := t.TempDir()
	if err := os.WriteFile(d+"/pem", data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ source, name, args string }{
		{"keyring: {service: agent, account: signing}", "secret-tool", "lookup service agent account signing"},
		{"aws_secrets_manager: {secret_id: apps/github, region: us-east-1}", "aws", "secretsmanager get-secret-value --secret-id apps/github --region us-east-1 --query SecretString --output json --no-cli-pager"},
		{"gcp_secret_manager: {project: sample-project, secret: github, version: latest}", "gcloud", "secrets versions access latest --project sample-project --secret github --quiet --format=get[private](payload.data)"},
	} {
		var src config.SecretSource
		if err := yaml.Unmarshal([]byte(tc.source), &src); err != nil {
			t.Fatal(err)
		}
		if _, err := provider(t.Context(), src, d); err == nil {
			t.Error("missing provider")
		}
		payload := data
		if tc.name == "aws" {
			payload, _ = json.Marshal(string(data))
		} else if tc.name == "gcloud" {
			payload = []byte(base64.URLEncoding.EncodeToString(data))
		}
		if err := os.WriteFile(d+"/pem", payload, 0600); err != nil {
			t.Fatal(err)
		}
		script := `#!/bin/sh
test "$*" = "` + tc.args + `" || exit 1
cat "${0%/*}/pem"
`
		if err := os.WriteFile(d+"/"+tc.name, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		raw, err := provider(t.Context(), src, d)
		key, _ := parse(raw)
		if err != nil || !bytes.Equal(raw, data) || !k.Equal(key) {
			t.Fatal(tc.name, err)
		}
		for _, script := range []string{"echo private-diagnostic >&2; exit 1", "head -c 70000 /dev/zero", "true"} {
			if err := os.WriteFile(d+"/"+tc.name, []byte("#!/bin/sh\n"+script), 0700); err != nil {
				t.Fatal(err)
			}
			if _, err = provider(t.Context(), src, d); err == nil || strings.Contains(err.Error(), "private-diagnostic") {
				t.Error("helper failure")
			}
		}
	}
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(ec)
	if _, err := parse(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})); err == nil {
		t.Error("EC key accepted")
	}
}

func TestHelperOutputLimit(t *testing.T) {
	for _, size := range []string{"65536", "70000"} {
		var out boundedOutput
		cmd := exec.CommandContext(t.Context(), "head", "-c", size, "/dev/zero")
		cmd.Stdout = &out
		err := cmd.Run()
		if size == "65536" && (err != nil || out.buf.Len() != maxSecret) || size == "70000" && (err == nil || out.buf.Len() > maxSecret) {
			t.Errorf("size %s retained %d, err %v", size, out.buf.Len(), err)
		}
	}
}

func TestResolveAWS(t *testing.T) {
	var s config.SecretSource
	if err := yaml.Unmarshal([]byte("aws_secrets_manager: {secret_id: demo, region: us-east-1}"), &s); err != nil {
		t.Fatal(err)
	}
	d := t.TempDir()
	for script, want := range map[string]string{`echo '"None"'`: "None", `echo '" x "'`: " x ", "echo null": "", "echo sentinel >&2; echo '\"sentinel\"'; exit 1": "", "exec sleep 5": ""} {
		if err := os.WriteFile(d+"/aws", []byte("#!/bin/sh\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		got, err := provider(ctx, s, d)
		cancel()
		if string(got) != want || (err == nil) != (want != "") || err != nil && strings.Contains(err.Error(), "sentinel") {
			t.Fatal("unsafe result", err)
		}
	}
}

func TestGCPBytes(t *testing.T) {
	var s config.SecretSource
	if err := yaml.Unmarshal([]byte("gcp_secret_manager: {project: sample-project, secret: test, version: latest}"), &s); err != nil {
		t.Fatal(err)
	}
	d := t.TempDir()
	for _, value := range []string{" a\n ", strings.Repeat("a", 65536), strings.Repeat("a", 65537)} {
		if err := os.WriteFile(d+"/encoded", []byte(base64.URLEncoding.EncodeToString([]byte(value))+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(d+"/gcloud", []byte("#!/bin/sh\ncat \"${0%/*}/encoded\""), 0700); err != nil {
			t.Fatal(err)
		}
		data, err := provider(t.Context(), s, d)
		if len(value) <= 65536 && (err != nil || string(data) != value) || len(value) > 65536 && (err == nil || data != nil) {
			t.Fatal("GCP byte framing", len(value), err)
		}
	}
}

func TestKeyringPipe(t *testing.T) {
	var s config.SecretSource
	if err := yaml.Unmarshal([]byte("keyring: {service: test, account: db}"), &s); err != nil {
		t.Fatal(err)
	}
	d := t.TempDir()
	if err := os.WriteFile(d+"/secret-tool", []byte("#!/bin/sh\ntest ! -t 1 || exit 1\ncat \"${0%/*}/secret\""), 0700); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"\n", " password \n", strings.Repeat("a", 65535) + "\n", strings.Repeat("a", 65536) + "\n"} {
		if err := os.WriteFile(d+"/secret", []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := provider(t.Context(), s, d)
		if len(v) > 65536 {
			if err == nil || got != nil {
				t.Error("oversize keyring result accepted")
			}
		} else if err != nil || string(got) != v {
			t.Errorf("changed %d-byte keyring result (got %d bytes)", len(v), len(got))
		}
	}
}

func TestHelperEnvironment(t *testing.T) {
	var s config.SecretSource
	if err := yaml.Unmarshal([]byte("keyring: {service: test, account: test}"), &s); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "synthetic")
	t.Setenv("UNRELATED_DAEMON_SECRET", "sentinel")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "synthetic")
	t.Setenv("HTTPS_PROXY", "invalid")
	dir := t.TempDir()
	script := `#!/bin/sh
test "$DBUS_SESSION_BUS_ADDRESS" = synthetic || exit 1
test -z "$UNRELATED_DAEMON_SECRET$AWS_SECRET_ACCESS_KEY$HTTPS_PROXY" || exit 1
printf ok`
	if err := os.WriteFile(dir+"/secret-tool", []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if data, err := provider(t.Context(), s, dir); err != nil || string(data) != "ok" {
		t.Fatal("unexpected helper environment", err)
	}
}

func TestGitHubLogin(t *testing.T) {
	d := t.TempDir()
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_RUNTIME_DIR", "GH_CONFIG_DIR", "XDG_CACHE_HOME"} {
		t.Setenv(k, d)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+d+"/missing")
	for _, k := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_HOST", "HTTPS_PROXY", "http_proxy", "ALL_PROXY", "GH_DEBUG", "GH_ENTERPRISE_TOKEN", "PATH"} {
		t.Setenv(k, "injected")
	}
	if _, err := githubLogin(t.Context(), []string{d}); err == nil {
		t.Fatal("missing gh")
	}
	for _, script := range []string{`test "$#" = 4
test "$*" = 'auth token --hostname github.com'
test "$GH_PROMPT_DISABLED" = 1
test "$GH_NO_UPDATE_NOTIFIER" = 1
test "$HOME" = "$GH_CONFIG_DIR"
test "$PWD" = /
if env | grep -q injected; then exit 1; fi
if read line; then exit 2; fi
echo synthetic`, "echo sensitive >&2; echo sensitive; exit 1", "head -c 70000 /dev/zero", "exec sleep 60"} {
		if err := os.WriteFile(d+"/gh", []byte("#!/bin/sh\nset -e\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		got, err := githubLogin(ctx, []string{d})
		cancel()
		if strings.HasSuffix(script, "synthetic") {
			if err != nil || string(got) != "synthetic\n" {
				t.Fatal("login failed", err)
			}
		} else if err == nil || got != nil || strings.Contains(err.Error(), "sensitive") {
			t.Fatal("unsafe helper failure")
		}
	}
}
