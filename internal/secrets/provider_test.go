package secrets

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"go.yaml.in/yaml/v3"
	"os"
	"os/exec"
	"strings"
	"testing"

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
		{"aws_secrets_manager: {secret_id: apps/github, region: us-east-1}", "aws", "secretsmanager get-secret-value --secret-id apps/github --region us-east-1 --query SecretString --output text --no-cli-pager"},
		{"gcp_secret_manager: {project: sample-project, secret: github, version: latest}", "gcloud", "secrets versions access latest --project sample-project --secret github --quiet"},
	} {
		var src config.KeySource
		if err := yaml.Unmarshal([]byte(tc.source), &src); err != nil {
			t.Fatal(err)
		}
		if _, err := provider(t.Context(), src, d); err == nil {
			t.Error("missing provider")
		}
		script := `#!/bin/sh
test "$*" = "` + tc.args + `" || exit 1
cat "${0%/*}/pem"
`
		if err := os.WriteFile(d+"/"+tc.name, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		key, err := provider(t.Context(), src, d)
		if err != nil || !k.Equal(key) {
			t.Fatal(tc.name, err)
		}
		for _, script := range []string{"echo private-diagnostic >&2; exit 1", "head -c 70000 /dev/zero", "echo invalid"} {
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
		if size == "65536" && (err != nil || out.buf.Len() != maxKey) || size == "70000" && (err == nil || out.buf.Len() > maxKey) {
			t.Errorf("size %s retained %d, err %v", size, out.buf.Len(), err)
		}
	}
}
