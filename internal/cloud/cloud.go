// Package cloud terminates scoped gcloud HTTPS connections on a dedicated port.
package cloud

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"agent-proxy/internal/config"
	"agent-proxy/internal/intercept"
	"agent-proxy/internal/secrets"
)

var services = []string{"compute.googleapis.com", "storage.googleapis.com", "cloudresourcemanager.googleapis.com", "servicenetworking.googleapis.com"}

type gateway struct {
	authorization string
	cert          tls.Certificate
	credentials   config.Cloud
	transport     *http.Transport
	log           *slog.Logger
}

func New(ctx context.Context, c config.Cloud, log *slog.Logger) (http.Handler, error) {
	cert, err := secrets.Certificate(ctx, c.Cert, c.Key)
	if err != nil {
		return nil, errors.New("invalid cloud key pair")
	}
	for _, name := range services {
		if cert.Leaf.VerifyHostname(name) != nil {
			return nil, errors.New("missing cloud certificate name")
		}
	}
	raw, err := secrets.Resolve(ctx, c.Password)
	if err != nil {
		return nil, err
	}
	password, err := intercept.Password(raw)
	if err != nil {
		return nil, err
	}
	auth := intercept.Authorization(password)
	return &gateway{authorization: auth, cert: cert, credentials: c, transport: &http.Transport{DialContext: intercept.Dial, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: time.Minute, IdleConnTimeout: time.Minute}, log: log}, nil
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !intercept.Authenticate(w, r, g.authorization) {
		g.log.Warn("deny", "reason", "client")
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
	conn := intercept.Accept(w, name, &g.cert)
	if conn == nil {
		g.log.Warn("deny")
		return
	}
	defer conn.Close()
	// One origin-form request per tunnel. Bound header parsing separately from streaming.
	limit := &io.LimitedReader{R: conn, N: 64 << 10}
	reader := bufio.NewReader(limit)
	req, err := http.ReadRequest(reader)
	if err != nil {
		return
	}
	limit.N = 1
	conn.SetDeadline(time.Now().Add(time.Hour))
	ctx, cancel := context.WithTimeout(r.Context(), time.Hour)
	defer cancel()
	// Hijacking detaches net/http's client disconnect watcher. No more
	// bytes are expected for the single bodyless request on this tunnel.
	if req.Body == http.NoBody {
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = reader.ReadByte()
			cancel()
		}()
		defer func() {
			conn.SetReadDeadline(time.Now())
			<-done
		}()
	}
	status := g.forward(ctx, conn, req, name)
	if status != 0 && ctx.Err() == nil {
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
	if err != nil || !secrets.ValidBearer(token) {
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
		return secrets.Resolve(ctx, c.Token)
	}
	return secrets.Refresh(ctx, c.Refresh)
}

func (g *gateway) Close() { g.transport.CloseIdleConnections() }
