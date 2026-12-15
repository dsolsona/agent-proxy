package secrets

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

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
		for _, s := range []config.SecretSource{{File: file}, {Env: "TEST_PEM"}} {
			got, err := Key(t.Context(), s)
			if err != nil || !key.Equal(got) {
				t.Fatal("key load")
			}
		}
	}
	t.Setenv("TEST_PEM", "invalid")
	for _, s := range []config.SecretSource{{}, {Env: "TEST_PEM"}, {File: file, Env: "TEST_PEM"}, {File: file + "missing"}} {
		if _, err := Key(t.Context(), s); err == nil {
			t.Fatal("invalid source")
		}
	}
}

func TestResolve(t *testing.T) {
	path := t.TempDir() + "/secret"
	for _, n := range []int{0, 1, 65536, 65537} {
		data := strings.Repeat(" ", n)
		t.Setenv("TEST_SECRET", data)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		for _, s := range []config.SecretSource{{File: path}, {Env: "TEST_SECRET"}} {
			got, err := Resolve(t.Context(), s)
			if (err == nil) != (n > 0 && n <= 65536) || err == nil && string(got) != data {
				t.Fatalf("length %d: %v", n, err)
			}
		}
	}
	t.Setenv("CANCELED_SECRET", "present")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Resolve(ctx, config.SecretSource{Env: "CANCELED_SECRET"}); err == nil {
		t.Fatal("canceled")
	}
}

func TestNonRegularFile(t *testing.T) {
	path := t.TempDir() + "/fifo"
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	writer, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := Resolve(ctx, config.SecretSource{File: path}); done <- err }()
	select {
	case err := <-done:
		if err == nil || strings.Contains(err.Error(), path) {
			t.Fatal("unsafe FIFO result")
		}
	case <-time.After(time.Second):
		writer.Close()
		<-done
		t.Fatal("FIFO outlived context deadline")
	}
}
