package secrets

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"testing"

	"agent-proxy/internal/config"
)

func TestKey(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	file := t.TempDir() + "/key"
	for typ, b := range map[string][]byte{"PRIVATE KEY": der, "RSA PRIVATE KEY": x509.MarshalPKCS1PrivateKey(key)} {
		data := pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: b})
		t.Setenv("TEST_PEM", string(data))
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		for _, s := range []config.KeySource{{File: file}, {Env: "TEST_PEM"}} {
			got, err := Key(t.Context(), s)
			if err != nil || !key.Equal(got) {
				t.Fatal("key load")
			}
		}
	}
	t.Setenv("TEST_PEM", "invalid")
	for _, s := range []config.KeySource{{}, {Env: "TEST_PEM"}, {File: file, Env: "TEST_PEM"}, {File: file + "missing"}} {
		if _, err := Key(t.Context(), s); err == nil {
			t.Fatal("invalid source")
		}
	}
}
