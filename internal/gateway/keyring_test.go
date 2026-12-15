//go:build keyringfixture

package gateway

import (
	"context"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"agent-proxy/internal/config"
	"agent-proxy/internal/secrets"
)

func TestDisposableKeyring(t *testing.T) {
	home := os.Getenv("HOME")
	if !strings.HasPrefix(home, "/tmp/ap-ring.") || !strings.HasPrefix(os.Getenv("DBUS_SESSION_BUS_ADDRESS"), "unix:path="+home+"/bus,") {
		t.Fatal("private bus required")
	}
	store := func(account, value string) {
		cmd := exec.CommandContext(t.Context(), "secret-tool", "store", "--label=fixture", "service", "fixture", "account", account)
		cmd.Stdin = strings.NewReader(value)
		if cmd.Run() != nil {
			t.Fatal("store failed")
		}
	}
	src := config.SecretSource{Keyring: &struct{ Service, Account string }{"fixture", "db.password"}}
	reject := func(ctx context.Context) {
		if b, e := secrets.Resolve(ctx, src); b != nil || e == nil || strings.Contains(e.Error(), "fixture") || strings.Contains(e.Error(), "password") {
			t.Fatal("unsafe failure")
		}
	}
	reject(t.Context())
	for _, v := range []string{" password \n", "rotated\r\n", strings.Repeat("a", 8000)} {
		store("db.password", v)
		if b, e := secrets.Resolve(t.Context(), src); e != nil || string(b) != v {
			t.Fatal("byte preservation", len(b), e)
		}
	}
	allListeners(t, func(doc string) string {
		return regexp.MustCompile(`\{(file|env): [^}]+\}`).ReplaceAllStringFunc(doc, func(ref string) string {
			_, name, _ := strings.Cut(strings.TrimSuffix(ref, "}"), ": ")
			switch name {
			case "missing", "db.password":
			case "LOCAL_KUBE":
				store(name, "before")
			default:
				if strings.HasPrefix(ref, "{env") {
					store(name, os.Getenv(name))
				} else {
					b, e := os.ReadFile(name)
					if e != nil {
						t.Fatal(e)
					}
					store(name, string(b))
				}
			}
			return "{keyring: {service: fixture, account: " + name + "}}"
		})
	}, func() { store("LOCAL_KUBE", "upstream"); store("LOCAL_MCP", strings.Repeat("z", 32)) })
	cmd := exec.CommandContext(t.Context(), "gdbus", "call", "--session", "--dest", "org.freedesktop.secrets", "--object-path", "/org/freedesktop/secrets", "--method", "org.freedesktop.Secret.Service.Lock", "['/org/freedesktop/secrets/collection/login']")
	if out, e := cmd.CombinedOutput(); e != nil || !strings.Contains(string(out), "/collection/login") {
		t.Fatal("lock failed", string(out))
	}
	reject(t.Context())
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+home+"/absent")
	reject(t.Context())
	l, err := net.Listen("unix", home+"/stall")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+home+"/stall")
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	reject(ctx)
	if ctx.Err() == nil {
		t.Fatal("expected stalled lookup")
	}
}
