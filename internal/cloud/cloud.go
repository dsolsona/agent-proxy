// Package cloud terminates scoped gcloud HTTPS connections on a dedicated port.
package cloud

import (
	"bufio"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"agent-proxy/internal/config"
)

var services = []string{"compute.googleapis.com", "storage.googleapis.com", "cloudresourcemanager.googleapis.com", "servicenetworking.googleapis.com"}

type gateway struct {
	authorization string
	cert          tls.Certificate
	credentials   config.Cloud
	transport     *http.Transport
	log           *slog.Logger
}

func New(c config.Cloud, log *slog.Logger) (http.Handler, error) {
	cert, err := tls.LoadX509KeyPair(c.Cert, c.Key)
	if err != nil {
		return nil, errors.New("invalid cloud key pair")
	}
	for _, name := range services {
		if cert.Leaf.VerifyHostname(name) != nil {
			return nil, errors.New("missing cloud certificate name")
		}
	}
	password, err := ClientPassword(c.Password)
	if err != nil {
		return nil, err
	}
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("ap:"+password))
	return &gateway{authorization: auth, cert: cert, credentials: c, transport: &http.Transport{DialContext: dial, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: time.Minute, IdleConnTimeout: time.Minute}, log: log}, nil
}

func dial(ctx context.Context, _, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port != "443" {
		return nil, errors.New("invalid endpoint")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host+".")
	if err != nil || len(ips) == 0 {
		return nil, errors.New("lookup failed")
	}
	for _, ip := range ips {
		if !(config.Policy{}).Public(ip.Unmap()) {
			return nil, errors.New("address denied")
		}
	}
	return new(net.Dialer).DialContext(ctx, "tcp4", netip.AddrPortFrom(ips[0].Unmap(), 443).String())
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	headers := r.Header.Values("Proxy-Authorization")
	if len(headers) != 1 || subtle.ConstantTimeCompare([]byte(headers[0]), []byte(g.authorization)) != 1 {
		g.log.Warn("deny", "reason", "client")
		w.Header().Set("Proxy-Authenticate", `Basic realm="agent-proxy"`)
		w.WriteHeader(http.StatusProxyAuthRequired)
		return
	}
	for _, name := range services {
		if r.Method == "CONNECT" && r.RequestURI == name+":443" && r.Host == r.RequestURI && r.ContentLength == 0 && len(r.TransferEncoding) == 0 {
			g.tunnel(w, r, name)
			return
		}
	}
	g.log.Warn("deny")
	w.WriteHeader(403)
}

func (g *gateway) tunnel(w http.ResponseWriter, r *http.Request, name string) {
	raw, b, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer raw.Close()
	raw.SetDeadline(time.Now().Add(15 * time.Second))
	if b.Reader.Buffered() != 0 {
		return
	}
	io.WriteString(raw, "HTTP/1.1 200 OK\r\n\r\n")
	conn := tls.Server(raw, &tls.Config{GetCertificate: func(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if h.ServerName != name {
			return nil, errors.New("unexpected SNI")
		}
		return &g.cert, nil
	}})
	if conn.Handshake() != nil {
		g.log.Warn("deny")
		return
	}
	defer conn.Close()
	// One origin-form request per tunnel. Bound header parsing separately from streaming.
	limit := &io.LimitedReader{R: conn, N: 64 << 10}
	req, err := http.ReadRequest(bufio.NewReader(limit))
	if err != nil {
		return
	}
	limit.N = 1 << 60
	raw.SetDeadline(time.Now().Add(time.Hour))
	ctx, cancel := context.WithTimeout(r.Context(), time.Hour)
	defer cancel()
	status := g.forward(ctx, conn, req, name)
	if status != 0 {
		g.log.Warn("deny", "status", status)
		io.WriteString(conn, "HTTP/1.1 "+statusText(status)+"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
	}
}

func statusText(code int) string {
	if code == 403 {
		return "403 Forbidden"
	}
	return "502 Bad Gateway"
}

func (g *gateway) forward(ctx context.Context, w io.Writer, r *http.Request, name string) int {
	if r.Host != name && r.Host != name+":443" || !strings.HasPrefix(r.RequestURI, "/") || r.URL.IsAbs() || r.Method != "GET" && r.Method != "HEAD" || r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
		return 403
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return 403
	}
	for k := range q {
		switch strings.ToLower(k) {
		case "key", "access_token", "oauth_token", "x-goog-signature", "x-goog-credential":
			return 403
		}
	}
	data, err := credential(ctx, g.credentials)
	token := strings.TrimSpace(string(data))
	if err != nil || token == "" {
		return 502
	}
	out := r.Clone(ctx)
	out.RequestURI = ""
	out.URL.Scheme = "https"
	out.URL.Host = name
	out.Host = name
	out.Close = false
	out.Header = make(http.Header)
	for _, key := range []string{"Range", "If-Match", "If-None-Match", "Accept"} {
		if v := r.Header.Get(key); v != "" {
			out.Header.Set(key, v)
		}
	}
	out.Header.Set("Authorization", "Bearer "+token)
	resp, err := g.transport.RoundTrip(out)
	if err != nil {
		return 502
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.StatusCode != http.StatusNotModified {
		return 403
	}
	g.log.Info("allow", "service", name)
	resp.Close = true
	resp.Write(w)
	return 0
}

// A host-owned helper selects and refreshes one dedicated identity.
// No client input enters argv, the environment or stdin.
func credential(ctx context.Context, c config.Cloud) ([]byte, error) {
	if c.Refresh == "" {
		return os.ReadFile(c.Token)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Refresh)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.Stderr = io.Discard
	return cmd.Output()
}

// ClientPassword reads the dedicated local CONNECT password shared with ap.
func ClientPassword(path string) (string, error) {
	data, err := os.ReadFile(path)
	password := strings.TrimSpace(string(data))
	decoded, parseErr := hex.DecodeString(password)
	if err != nil || parseErr != nil || len(decoded) != 32 {
		return "", errors.New("cloud proxy password requires 32 hex-encoded bytes")
	}
	return password, nil
}
