//go:build keyringfixture

package database

import (
	"testing"

	"agent-proxy/internal/config"
	"agent-proxy/internal/ringtest"
)

func TestDisposableKeyring(t *testing.T) {
	r := config.Resource{Secret: ringtest.Store(t, "session", " first\n")}
	for _, value := range []string{" first\n", "second\r\n"} {
		if password(t.Context(), r) != value {
			t.Fatal("session password stale or modified")
		}
		ringtest.Store(t, "session", "second\r\n")
	}
}
