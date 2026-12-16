//go:build keyringfixture

package githubapp

import (
	"crypto/rsa"
	"os"
	"testing"

	"agent-proxy/internal/config"
	"agent-proxy/internal/ringtest"
)

func TestDisposableKeyring(t *testing.T) {
	testPersonalRotation(t, func(value string) config.SecretSource { return ringtest.Store(t, "personal", value) })
	testTokens(t, func() (config.GitHub, *rsa.PublicKey) {
		cfg, key := fixture(t)
		b, err := os.ReadFile(cfg.PrivateKey.File)
		if err != nil {
			t.Fatal(err)
		}
		cfg.PrivateKey = ringtest.Store(t, "sign", string(b))
		return cfg, key
	})
}
