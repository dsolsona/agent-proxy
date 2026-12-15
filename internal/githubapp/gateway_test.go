package githubapp

import (
	"agent-proxy/internal/config"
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
	"sync/atomic"
	"testing"
	"time"
)

func certificate(t *testing.T, c *config.GitHub) tls.Certificate {
	t.Helper()
	d := t.TempDir()
	c.Cert = d + "/ca"
	c.Key = d + "/key"
	c.ClientToken = d + "/password"
	if err := exec.Command("openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-days", "1", "-subj", "/CN=test", "-addext", "subjectAltName=DNS:github.com,DNS:api.github.com", "-keyout", c.Key, "-out", c.Cert).Run(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.ClientToken, []byte(strings.Repeat("ab", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	cert, err := tls.LoadX509KeyPair(c.Cert, c.Key)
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
}

func setup(t *testing.T, h http.Handler) *rig {
	t.Helper()
	cfg, _ := fixture(t)
	cert := certificate(t, &cfg)
	f := &rig{cfg: cfg, roots: x509.NewCertPool()}
	f.roots.AddCert(cert.Leaf)
	now := func() time.Time { return time.Now().Add(time.Duration(f.offset.Load())) }
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.ServerName != r.Host || r.Header.Get("Cookie")+r.Header.Get("Proxy-Authorization")+r.Header.Get("X-Forwarded-For") != "" {
			t.Error("upstream identity")
		}
		if r.URL.Path == "/app/installations/34/access_tokens" {
			n := f.mints.Add(1)
			w.WriteHeader(201)
			fmt.Fprintf(w, `{"token":"fixture-token-%d","expires_at":%q,"permissions":{"contents":"write","issues":"read","pull_requests":"write"}}`, n, now().Add(time.Hour).Format(time.RFC3339))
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
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: f.roots}, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", upstream.Listener.Addr().String())
	}}
	t.Cleanup(tr.CloseIdleConnections)
	g, err := newGateway(config.Config{GitHub: &cfg}, slog.New(slog.DiscardHandler), tr, now)
	if err != nil {
		t.Fatal(err)
	}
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
