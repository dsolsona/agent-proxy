package cloud

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-proxy/internal/config"
)

func TestCloud(t *testing.T) {
	dir := t.TempDir()
	c := config.Cloud{Cert: dir + "/cert", Key: config.SecretSource{File: dir + "/key"}, Token: config.SecretSource{File: dir + "/token"}}
	if data, err := exec.Command("openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-days", "1", "-subj", "/CN=test", "-addext", "subjectAltName=DNS:"+strings.Join(services, ",DNS:"), "-keyout", c.Key.File, "-out", c.Cert).CombinedOutput(); err != nil {
		t.Fatal(string(data), err)
	}
	if err := os.WriteFile(c.Token.File, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	c.Password.File = dir + "/password"
	if _, err := New(t.Context(), c, slog.Default()); err == nil {
		t.Fatal("missing password accepted")
	}
	if err := os.WriteFile(c.Password.File, []byte(strings.Repeat("ab", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	logFile, err := os.CreateTemp(dir, "log")
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	logs := func() string {
		data, err := os.ReadFile(logFile.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	h, err := New(t.Context(), c, slog.New(slog.NewTextHandler(logFile, nil)))
	if err != nil {
		t.Fatal(err)
	}
	g := h.(*gateway)
	roots := x509.NewCertPool()
	roots.AddCert(g.cert.Leaf)
	var seen sync.Map
	entered, disconnected, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" || r.Header.Get("Authorization") != "Bearer synthetic" || r.Header.Get("Cookie") != "" || r.TLS.ServerName != r.Host {
			t.Error("identity mismatch")
		}
		seen.Store(r.Host, true)
		if r.URL.Path == "/cancel" {
			close(entered)
			select {
			case <-r.Context().Done():
				close(disconnected)
			case <-release:
			}
			return
		}
		if r.URL.Path == "/conditional" && r.Header.Get("If-None-Match") == `"tag"` {
			w.Header().Set("ETag", `"tag"`)
			w.WriteHeader(304)
			return
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "https://denied.invalid", 302)
			return
		}
		if r.URL.Path == "/stream" {
			for range 256 {
				io.WriteString(w, strings.Repeat("x", 8192))
				w.(http.Flusher).Flush()
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, map[string]string{
			services[0]: `{"items":{"zones/test":{"instances":[{"name":"fixture","selfLink":"https://compute.googleapis.com/compute/v1/projects/agent-proxy-test/zones/test/instances/fixture","zone":"https://compute.googleapis.com/compute/v1/projects/agent-proxy-test/zones/test"}]}}}`,
			services[1]: `{"items":[{"name":"fixture"}]}`,
			services[2]: `{"projectNumber":"123456789","projectId":"agent-proxy-test"}`,
			services[3]: `{"connections":[{"peering":"fixture"}]}`,
		}[r.Host])
	}))
	upstream.TLS = &tls.Config{Certificates: []tls.Certificate{g.cert}}
	upstream.StartTLS()
	defer upstream.Close()
	defer close(release)
	g.transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", upstream.Listener.Addr().String())
	}}
	defer g.transport.CloseIdleConnections()
	proxy := httptest.NewServer(g)
	defer proxy.Close()
	u, _ := url.Parse(proxy.URL)
	client := func(sni string) *http.Client {
		return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(u), TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: sni}}}
	}
	for _, user := range []*url.Userinfo{nil, url.UserPassword("ap", "invalid")} {
		u.User = user
		if res, err := client("").Get("https://" + services[0]); err == nil {
			res.Body.Close()
			t.Error("unauthenticated CONNECT accepted")
		}
	}
	u.User = url.UserPassword("ap", strings.Repeat("ab", 32))
	for _, name := range []string{"iamcredentials.googleapis.com", "unknown.invalid", "oauth2.googleapis.com"} {
		if _, err := client("").Get("https://" + name); err == nil {
			t.Fatal(name)
		}
	}
	base := "https://" + services[0]
	if _, err := client(services[1]).Get(base); err == nil {
		t.Fatal("SNI")
	}
	for _, path := range []string{"/conditional", "/wrong", "/redirect", "/?access_token=secret", "/stream"} {
		r, _ := http.NewRequest("GET", base+path, nil)
		r.Header.Set("Authorization", "Bearer caller")
		r.Header.Set("Cookie", "caller")
		r.Header.Set("If-None-Match", `"tag"`)
		if path == "/wrong" {
			r.Host = services[1]
		}
		res, err := client("").Do(r)
		if err != nil {
			t.Fatal(err)
		}
		n, err := io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if path == "/conditional" {
			if res.StatusCode != 304 || res.Header.Get("ETag") != `"tag"` || n != 0 {
				t.Errorf("conditional status %d", res.StatusCode)
			}
		} else if path == "/stream" {
			if err != nil || n != 2<<20 {
				t.Fatal(n, err)
			}
		} else if res.StatusCode != 403 {
			t.Fatal(path, res.StatusCode)
		}
	}
	t.Run("client disconnect", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, "GET", base+"/cancel", nil)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			if resp, err := client("").Do(req); err == nil {
				resp.Body.Close()
			}
		}()
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("request did not arrive")
		}
		cancel()
		<-done
		select {
		case <-disconnected:
		case <-time.After(time.Second):
			t.Error("client disconnected but upstream still active")
		}
	})
	if os.Getenv("AP_GCLOUD_TEST") != "" {
		clientDir := dir + "/.config/agent-proxy/client"
		if err := os.MkdirAll(clientDir, 0700); err != nil {
			t.Fatal(err)
		}
		for dst, src := range map[string]string{"cloud.pem": c.Cert, "cloud.password": c.Password.File} {
			if err := os.Link(src, clientDir+"/"+dst); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(clientDir+"/cloud.addr", []byte(strings.TrimPrefix(proxy.URL, "http://")), 0600); err != nil {
			t.Fatal(err)
		}
		seen.Clear()
		for _, args := range []string{"compute instances list", "storage buckets list", "services vpc-peerings list --network=test"} {
			cmd := exec.CommandContext(t.Context(), "../../bin/ap", strings.Fields("gcloud "+args+" --project=agent-proxy-test --format=json")...)
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir}
			out, err := cmd.CombinedOutput()
			if err != nil || !bytes.Contains(out, []byte("fixture")) {
				t.Fatalf("%s: %v %s %s", args, err, out, logs())
			}
		}
		for _, name := range services {
			if _, ok := seen.Load(name); !ok {
				t.Error(name)
			}
		}
	}
	for _, secret := range []string{g.authorization, strings.Repeat("ab", 32), "synthetic", "caller", "secret", "/stream"} {
		if strings.Contains(logs(), secret) {
			t.Fatal("log leak")
		}
	}
}

func TestRefresh(t *testing.T) {
	c := config.Cloud{Refresh: t.TempDir() + "/refresh"}
	for _, token := range []string{"one", "two", ""} {
		script := "#!/bin/sh\necho " + token
		if token == "" {
			script = "#!/bin/sh\nexit 1"
		}
		if err := os.WriteFile(c.Refresh, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		data, err := credential(t.Context(), c)
		if (err != nil) != (token == "") || strings.TrimSpace(string(data)) != token {
			t.Fatal("refresh")
		}
	}
}

func TestWrongUpstreamIdentity(t *testing.T) {
	// Trust this issuer but require the actual service name, absent from the test certificate.
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("authenticated request reached the wrong origin")
	}))
	defer upstream.Close()
	pool := x509.NewCertPool()
	pool.AddCert(upstream.Certificate())
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", upstream.Listener.Addr().String())
	}}
	defer tr.CloseIdleConnections()
	file := t.TempDir() + "/token"
	if err := os.WriteFile(file, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	g := gateway{credentials: config.Cloud{Token: config.SecretSource{File: file}}, transport: tr, log: slog.Default()}
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = services[0]
	if status := g.forward(t.Context(), io.Discard, req, req.Host); status != 502 {
		t.Fatal(status)
	}
}

func TestRefreshFailure(t *testing.T) {
	c := config.Cloud{Refresh: t.TempDir() + "/refresh"}
	for _, script := range []string{"echo sentinel;exit 1", "head -c 65537 /dev/zero", "true"} {
		if err := os.WriteFile(c.Refresh, []byte("#!/bin/sh\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
		if b, err := credential(t.Context(), c); err == nil || b != nil || strings.Contains(err.Error(), "sentinel") {
			t.Fatal("unsafe refresh result")
		}
	}
}

func TestSecretRotation(t *testing.T) {
	d := t.TempDir()
	helper := d + "/helper"
	marker := d + "/called"
	if err := os.WriteFile(helper, []byte("#!/bin/sh\ntouch '"+marker+"'\necho token"), 0700); err != nil {
		t.Fatal(err)
	}
	seen := make(chan string, 4)
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("Authorization")
		w.WriteHeader(204)
	}))
	defer s.Close()
	tr := s.Client().Transport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", s.Listener.Addr().String())
	}
	tr.TLSClientConfig.ServerName = "127.0.0.1"
	defer tr.CloseIdleConnections()
	g := gateway{credentials: config.Cloud{Refresh: helper}, transport: tr, log: slog.Default()}
	req := httptest.NewRequest("POST", "/", nil)
	req.Host = services[0]
	if status := g.forward(t.Context(), io.Discard, req, req.Host); status != 403 {
		t.Fatal(status)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("denied request ran helper")
	}
	req.Method = "GET"
	g.credentials = config.Cloud{Token: config.SecretSource{File: d + "/token"}}
	for _, v := range []string{"one", "", "bad\nvalue", "two"} {
		if err := os.WriteFile(g.credentials.Token.File, []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
		status := g.forward(t.Context(), io.Discard, req, req.Host)
		if v == "one" || v == "two" {
			if status != 0 || <-seen != "Bearer "+v {
				t.Fatal("stale token", status)
			}
		} else if status != 502 || len(seen) > 0 {
			t.Fatal("invalid token reached upstream")
		}
	}
}
