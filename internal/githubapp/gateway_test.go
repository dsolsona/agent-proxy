package githubapp

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agent-proxy/internal/config"
)

func certificate(t *testing.T, c *config.GitHub) tls.Certificate {
	t.Helper()
	d := t.TempDir()
	c.Cert = d + "/server"
	c.Key.File = d + "/key"
	c.ClientToken.File = d + "/password"
	openssl := func(args ...string) {
		t.Helper()
		cmd := exec.Command("openssl", args...)
		cmd.Dir = d
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	}
	openssl("req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-days", "1", "-subj", "/CN=test-ca", "-addext", "basicConstraints=critical,CA:TRUE", "-keyout", "ca.key", "-out", "ca")
	openssl("req", "-new", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-subj", "/CN=test", "-keyout", "key", "-out", "csr")
	if err := os.WriteFile(d+"/ext", []byte("subjectAltName=DNS:github.com,DNS:api.github.com\nextendedKeyUsage=serverAuth\nbasicConstraints=critical,CA:FALSE\n"), 0600); err != nil {
		t.Fatal(err)
	}
	openssl("x509", "-req", "-in", "csr", "-CA", "ca", "-CAkey", "ca.key", "-CAcreateserial", "-days", "1", "-extfile", "ext", "-out", "server")
	if err := os.WriteFile(c.ClientToken.File, []byte(strings.Repeat("ab", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	cert, err := tls.LoadX509KeyPair(c.Cert, c.Key.File)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

type rig struct {
	cfg          config.GitHub
	proxy        *httptest.Server
	roots        *x509.CertPool
	mints, calls atomic.Int32
	offset       atomic.Int64
	account      atomic.Int64
}

func setup(t *testing.T, h http.Handler) *rig {
	t.Helper()
	return setupWith(t, h, certificate)
}

func setupWith(t *testing.T, h http.Handler, issue func(*testing.T, *config.GitHub) tls.Certificate) *rig {
	t.Helper()
	cfg, _ := fixture(t)
	cert := issue(t, &cfg)
	f := &rig{cfg: cfg, roots: x509.NewCertPool()}
	f.account.Store(123)
	ca, err := os.ReadFile(filepath.Join(filepath.Dir(cfg.Cert), "ca"))
	if err != nil || !f.roots.AppendCertsFromPEM(ca) {
		t.Fatal("test CA")
	}
	now := func() time.Time { return time.Now().Add(time.Duration(f.offset.Load())) }
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.ServerName != r.Host || r.Header.Get("Cookie")+r.Header.Get("Proxy-Authorization")+r.Header.Get("X-Forwarded-For") != "" {
			t.Error("upstream identity")
		}
		if r.URL.Path == "/app/installations/34/access_tokens" {
			if cfg.Auth != nil {
				t.Error("unexpected App fallback")
			}
			n := f.mints.Add(1)
			w.WriteHeader(201)
			fmt.Fprintf(w, `{"token":"fixture-token-%d","expires_at":%q,"permissions":{"contents":"write","issues":"read","pull_requests":"write"}}`, n, now().Add(time.Hour).Format(time.RFC3339))
			return
		}
		if r.URL.Path == "/user" && cfg.Auth != nil {
			n := f.mints.Add(1)
			if r.Method != "GET" || r.Header.Get("Authorization") != fmt.Sprintf("Bearer fixture-token-%d", n) {
				t.Error("personal credential")
			}
			fmt.Fprintf(w, `{"id":%d,"login":"fixture"}`, f.account.Load())
			return
		}
		token := fmt.Sprintf("fixture-token-%d", f.mints.Load())
		if r.Host == "github.com" {
			u, p, ok := r.BasicAuth()
			if !ok || u != "x-access-token" || p != token {
				t.Error("Git credential")
			}
		} else if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("API credential")
		}
		if r.URL.Path == "/installation/repositories" {
			io.WriteString(w, `{"total_count":1,"repositories":[{"id":7,"node_id":"R_1","full_name":"demo/project"}]}`)
			return
		}
		f.calls.Add(1)
		h.ServeHTTP(w, r)
	}))
	upstream.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	upstream.StartTLS()
	t.Cleanup(upstream.Close)
	tr := fixtureTransport(t, upstream, f.roots)
	g, err := newGateway(t.Context(), config.Config{GitHub: &cfg}, slog.New(slog.DiscardHandler), tr, now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(g.Close)
	f.proxy = httptest.NewServer(g)
	t.Cleanup(f.proxy.Close)
	return f
}

func (f *rig) client(auth bool, sni string) *http.Client {
	u, _ := url.Parse(f.proxy.URL)
	if auth {
		u.User = url.UserPassword("ap", strings.Repeat("ab", 32))
	}
	return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(u), TLSClientConfig: &tls.Config{RootCAs: f.roots, ServerName: sni}}}
}

func TestBoundary(t *testing.T) {
	f := setup(t, http.NotFoundHandler())
	f.offset.Store(int64(time.Hour))
	for _, host := range []string{"github.com", "api.github.com"} {
		for _, c := range []*http.Client{f.client(false, ""), f.client(true, "wrong.invalid")} {
			if resp, err := c.Get("https://" + host + "/"); err == nil {
				resp.Body.Close()
				t.Error("bad tunnel")
			}
		}
		for _, path := range []string{"/", "/repos/other/project", "/demo/private.git/info/refs?service=git-upload-pack", "/repos/demo/project?access_token=x", "/app/installations/34/access_tokens"} {
			r, _ := http.NewRequest("GET", "https://"+host+path, nil)
			resp, err := f.client(true, "").Do(r)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != 403 {
				t.Error(resp.StatusCode)
			}
		}
	}
	if _, err := f.client(true, "").Get("https://other.invalid/"); err == nil {
		t.Error("unknown host")
	}
	if f.calls.Load() != 0 || f.mints.Load() != 1 {
		t.Fatal("denial triggered upstream")
	}
}

func TestFraming(t *testing.T) {
	for _, headers := range []string{"Content-Length: 2\r\nTransfer-Encoding: chunked", "Content-Length: 0\r\nContent-Length: 0", " Transfer-Encoding: chunked", "X: " + strings.Repeat("a", 65536)} {
		c := &readConn{Reader: bytes.NewReader([]byte("POST / HTTP/1.1\r\n" + headers + "\r\n\r\n"))}
		if _, err := framed(c); err == nil {
			t.Error("ambiguous framing")
		}
	}
}

type readConn struct {
	net.Conn
	Reader io.Reader
}

func (c *readConn) Read(b []byte) (int, error) { return c.Reader.Read(b) }

func TestSanitizedResponses(t *testing.T) {
	f := setup(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", "fixture-token-1")
		w.Header().Set("Link", `<https://api.github.com/repos/other/project/issues?page=2>; rel="next"`)
		io.WriteString(w, `{"errors":[{"message":"private-diagnostic"}],"token":"fixture-token-1"}`)
	}))
	for _, path := range []string{"/repos/demo/project/issues", "/graphql"} {
		method, body := "GET", ""
		if path == "/graphql" {
			method = "POST"
			body = graph(documents["issue"], `{"owner":"demo","repo":"project","number":1}`)
		}
		r, _ := http.NewRequest(method, "https://api.github.com"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		for _, key := range []string{"Cookie", "X-Forwarded-For", "Authorization", "Proxy-Authorization"} {
			r.Header.Set(key, "guest-secret")
		}
		resp, err := f.client(true, "").Do(r)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 502 || strings.Contains(string(b), "private") || strings.Contains(string(b), "fixture-token") || resp.Header.Get("ETag")+resp.Header.Get("Link") != "" {
			t.Error("sensitive response")
		}
	}
}

// Keep all production transport settings except the socket address and
// trusted roots. In particular, preserve TLS hostname verification.
func fixtureTransport(t *testing.T, server *httptest.Server, roots *x509.CertPool) *http.Transport {
	t.Helper()
	tr := upstreamTransport()
	if tr.Proxy != nil {
		t.Fatal("ambient upstream proxy enabled")
	}
	if tr.TLSClientConfig == nil {
		tr.TLSClientConfig = &tls.Config{}
	}
	tr.TLSClientConfig.RootCAs = roots
	tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", server.Listener.Addr().String())
	}
	t.Cleanup(tr.CloseIdleConnections)
	return tr
}

func TestUpstreamTLS(t *testing.T) {
	reject := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unverified origin reached") })
	wrongName := httptest.NewTLSServer(reject)
	defer wrongName.Close()
	trusted := x509.NewCertPool()
	trusted.AddCert(wrongName.Certificate())
	untrusted := httptest.NewUnstartedServer(reject)
	untrusted.TLS = &tls.Config{Certificates: []tls.Certificate{certificate(t, &config.GitHub{})}}
	untrusted.StartTLS()
	defer untrusted.Close()
	for _, tc := range []struct {
		server    *httptest.Server
		roots     *x509.CertPool
		wrongName bool
	}{
		{wrongName, trusted, true}, {untrusted, x509.NewCertPool(), false},
	} {
		tr := fixtureTransport(t, tc.server, tc.roots)
		for _, host := range []string{"github.com", "api.github.com"} {
			r, _ := http.NewRequest("GET", "https://"+host, nil)
			resp, err := tr.RoundTrip(r)
			if err == nil {
				resp.Body.Close()
				t.Fatal("accepted TLS")
			}
			_, mismatch := errors.AsType[x509.HostnameError](err)
			_, unknown := errors.AsType[x509.UnknownAuthorityError](err)
			if tc.wrongName && !mismatch || !tc.wrongName && !unknown {
				t.Error("unexpected TLS failure", err)
			}
		}
	}
}

func TestStartupRefusal(t *testing.T) {
	cfg, _ := fixture(t)
	certificate(t, &cfg)
	tr := roundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		w.WriteHeader(422)
		io.WriteString(w, "sensitive")
		return w.Result(), nil
	})
	if h, err := newGateway(t.Context(), config.Config{GitHub: &cfg}, slog.Default(), tr, time.Now); h != nil || err == nil || !strings.Contains(err.Error(), "422") || strings.Contains(err.Error(), "sensitive") {
		t.Fatal("refused grant")
	}
}

func TestAuditAndTimeout(t *testing.T) {
	cfg, _ := fixture(t)
	var logs bytes.Buffer
	tr := roundTrip(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, fmt.Errorf("private-network-error")
	})
	g := gateway{source: &tokens{cfg: cfg, tr: tr, now: time.Now, value: "test-credential", renew: time.Now().Add(time.Hour)}, log: slog.New(slog.NewJSONHandler(&logs, nil))}
	for host, path := range map[string]string{"github.com": "/demo/project.git/info/refs?service=git-upload-pack", "api.github.com": "/repos/demo/project"} {
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		r := httptest.NewRequestWithContext(ctx, "GET", path, nil)
		r.Host = host
		r.Header.Set("Cookie", "private-cookie")
		w := httptest.NewRecorder()
		g.forward(w, r, host)
		cancel()
		if w.Code != 502 {
			t.Fatal(w.Code)
		}
		for _, word := range []string{"test-credential", "private-network-error", "private-cookie", path, "service="} {
			if strings.Contains(logs.String()+w.Body.String(), word) {
				t.Fatal("audit leak")
			}
		}
		for _, change := range []func(*http.Request){
			func(r *http.Request) { r.Host = "other.invalid" },
			func(r *http.Request) { r.Host = host + ":444" },
			func(r *http.Request) { r.RequestURI = "https://" + host + path },
			func(r *http.Request) { r.Header.Set("Upgrade", "websocket") },
			func(r *http.Request) { r.Header.Set("X-HTTP-Method-Override", "DELETE") },
			func(r *http.Request) { r.Method = "CONNECT" },
		} {
			req := httptest.NewRequest("GET", path, nil)
			req.Host = host
			change(req)
			w := httptest.NewRecorder()
			g.forward(w, req, host)
			if w.Code != 403 {
				t.Fatal("invalid target")
			}
		}
	}
}

type grantRefusal struct{ closed bool }

func (*grantRefusal) RoundTrip(*http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	w.WriteHeader(403)
	return w.Result(), nil
}
func (tr *grantRefusal) CloseIdleConnections() { tr.closed = true }

func TestGrantFailureCleanup(t *testing.T) {
	cfg, _ := fixture(t)
	certificate(t, &cfg)
	tr := new(grantRefusal)
	if _, err := New(t.Context(), config.Config{GitHub: &cfg}, slog.Default(), tr); err == nil || !tr.closed {
		t.Fatal("failed startup retained grant transport")
	}
}
