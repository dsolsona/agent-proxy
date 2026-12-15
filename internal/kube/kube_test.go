package kube

import (
	"agent-proxy/internal/config"
	"encoding/pem"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
)

func TestIdentity(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer host" || r.Header.Get("Impersonate-User") != "" || r.Header.Get("X-Remote-User") != "" || r.Header.Get("Cookie") != "" {
			t.Error("caller identity crossed gateway")
		}
		if r.Header.Get("If-None-Match") == `"tag"` {
			w.Header().Set("ETag", `"tag"`)
			w.WriteHeader(304)
			return
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "https://example.invalid", 302)
			return
		}
		w.WriteHeader(204)
	}))
	defer s.Close()
	d := t.TempDir()
	c := config.Config{Listen: netip.MustParseAddrPort("127.0.0.1:3131"), Kube: &config.Kube{Server: netip.MustParseAddrPort(s.Listener.Addr().String()), CA: d + "/ca", Token: config.SecretSource{File: d + "/token"}, Context: "test"}}
	if err := os.WriteFile(c.Kube.CA, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := New(c, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = c.Listen.String()
	req.Header["Origin"] = []string{"", "untrusted"}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Errorf("ambiguous origin: %d", w.Code)
	}
	var out strings.Builder
	if Write(&out, c) != nil || strings.Contains(out.String(), d) {
		t.Fatal("host state exposed")
	}
	for _, want := range []string{"server: https://127.0.0.1:3131", "test-gateway.pem", "test.pem", "test.key"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, code := range []int{502, 204, 304, 403, 502} {
		req := httptest.NewRequest("GET", "/", nil)
		req.Host = c.Listen.String()
		if code == 304 {
			req.Header.Set("If-None-Match", `"tag"`)
		}
		if code == 403 {
			req.Host = "unexpected"
		}
		if code == 502 {
			req.URL.Path = "/redirect"
		}
		for _, key := range []string{"Authorization", "Impersonate-User", "X-Remote-User", "Cookie"} {
			req.Header.Set(key, "caller")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if code == 304 && w.Header().Get("ETag") != `"tag"` {
			t.Error("missing validator")
		}
		if w.Code != code {
			t.Fatal(w.Code)
		}
		if err := os.WriteFile(c.Kube.Token.File, []byte("host"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSecretRotation(t *testing.T) {
	seen := make(chan string, 8)
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("Authorization")
		w.WriteHeader(204)
	}))
	defer s.Close()
	ca := t.TempDir() + "/ca"
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	c := config.Config{Listen: netip.MustParseAddrPort("127.0.0.1:3131"), Kube: &config.Kube{Server: netip.MustParseAddrPort(s.Listener.Addr().String()), CA: ca, Token: config.SecretSource{Env: "TEST_KUBE"}}}
	h, err := New(c, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		token string
		code  int
	}{{"", 403}, {"one", 204}, {"", 502}, {"bad\r\nheader", 502}, {"two", 204}} {
		t.Setenv("TEST_KUBE", tc.token)
		r := httptest.NewRequest("GET", "/", nil)
		if tc.code != 403 {
			r.Host = c.Listen.String()
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatal(w.Code)
		}
		if tc.code == 204 && <-seen != "Bearer "+tc.token {
			t.Fatal("stale token")
		}
		if len(seen) != 0 {
			t.Fatal("unexpected upstream request")
		}
	}
}
