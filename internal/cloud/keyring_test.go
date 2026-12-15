//go:build keyringfixture

package cloud

import (
	"testing"

	"agent-proxy/internal/config"
	"agent-proxy/internal/ringtest"
)

func TestDisposableKeyring(t *testing.T) {
	c := config.Cloud{Token: ringtest.Store(t, "cloud", "first")}
	for _, value := range []string{"first", "second"} {
		if b, e := credential(t.Context(), c); e != nil || string(b) != value {
			t.Fatal("stale cloud token")
		}
		ringtest.Store(t, "cloud", "second")
	}
}
