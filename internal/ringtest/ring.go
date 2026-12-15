//go:build keyringfixture

// Package ringtest provisions synthetic values only on the fixture's private bus.
package ringtest

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"agent-proxy/internal/config"
)

func Check(t *testing.T) {
	t.Helper()
	home := os.Getenv("HOME")
	if !strings.HasPrefix(home, "/tmp/ap-ring.") || !strings.HasPrefix(os.Getenv("DBUS_SESSION_BUS_ADDRESS"), "unix:path="+home+"/bus,") || os.Getenv("XDG_RUNTIME_DIR") != home+"/run" {
		t.Fatal("private bus required")
	}
}

func Store(t *testing.T, account, value string) config.SecretSource {
	t.Helper()
	Check(t)
	cmd := exec.CommandContext(t.Context(), "/usr/bin/secret-tool", "store", "--label=fixture", "service", "fixture", "account", account)
	cmd.Stdin = strings.NewReader(value)
	if cmd.Run() != nil {
		t.Fatal("store failed")
	}
	return config.SecretSource{Keyring: &struct{ Service, Account string }{"fixture", account}}
}
