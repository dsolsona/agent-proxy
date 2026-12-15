package githubapp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"agent-proxy/internal/config"
	"agent-proxy/internal/intercept"
	"agent-proxy/internal/secrets"
)

type gateway struct {
	auth   string
	cert   tls.Certificate
	source *tokens
	log    *slog.Logger
}

func New(ctx context.Context, c config.Config, l *slog.Logger, tr http.RoundTripper) (http.Handler, error) {
	if tr == nil {
		tr = upstreamTransport()
	}
	return newGateway(ctx, c, l, tr, time.Now)
}

func upstreamTransport() *http.Transport {
	return &http.Transport{
		DialContext:            intercept.Dial,
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  time.Minute,
		IdleConnTimeout:        time.Minute,
		MaxResponseHeaderBytes: 64 << 10,
		DisableCompression:     true,
	}
}

func newGateway(ctx context.Context, c config.Config, l *slog.Logger, tr http.RoundTripper, now func() time.Time) (*gateway, error) {
	cfg := *c.GitHub
	cert, err := secrets.Certificate(ctx, cfg.Cert, cfg.Key)
	if err != nil {
		return nil, errors.New("invalid github certificate or key")
	}
	leaf := cert.Leaf
	serverAuth := len(leaf.ExtKeyUsage) == 0 || slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth) || slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageAny)
	if !serverAuth || leaf.IsCA || len(leaf.DNSNames) != 2 ||
		!slices.Contains(leaf.DNSNames, "github.com") || !slices.Contains(leaf.DNSNames, "api.github.com") ||
		len(leaf.IPAddresses)+len(leaf.URIs)+len(leaf.EmailAddresses) != 0 ||
		now().Before(leaf.NotBefore) || !now().Before(leaf.NotAfter) {
		return nil, errors.New("github.cert requires valid github.com and api.github.com SANs")
	}
	raw, err := secrets.Resolve(ctx, cfg.ClientToken)
	if err != nil {
		return nil, err
	}
	pass, err := intercept.Password(raw)
	if err != nil {
		return nil, errors.New("invalid github.client_token")
	}
	s := &tokens{lifetime: ctx, cfg: cfg, tr: tr, now: now}
	g := &gateway{intercept.Authorization(pass), cert, s, l}
	if _, err = s.Token(ctx); err != nil {
		g.Close()
		return nil, err
	}
	return g, nil
}

func (g *gateway) Close() {
	g.source.wg.Wait()
	if t, ok := g.source.tr.(interface{ CloseIdleConnections() }); ok {
		t.CloseIdleConnections()
	}
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !intercept.Authenticate(w, r, g.auth) {
		g.log.Warn("deny", "reason", "client")
		return
	}
	if r.Method != "CONNECT" || r.RequestURI != r.Host || r.Host != "github.com:443" && r.Host != "api.github.com:443" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.Header.Get("Upgrade") != "" {
		g.log.Warn("deny", "reason", "connect")
		w.WriteHeader(403)
		return
	}
	host := strings.TrimSuffix(r.Host, ":443")
	conn := intercept.Accept(w, host, &g.cert)
	if conn == nil {
		g.log.Warn("deny", "reason", "tls")
		return
	}
	defer conn.Close()
	reader, err := framed(conn)
	if err != nil {
		g.log.Warn("deny", "reason", "framing")
		return
	}
	// One HTTP/1.1 exchange. net/http handles Continue, streaming and client disconnects.
	single := &oneConn{Conn: conn, reader: reader, done: make(chan struct{})}
	srv := http.Server{DisableGeneralOptionsHandler: true,
		BaseContext: func(net.Listener) context.Context { return r.Context() }, ReadHeaderTimeout: 15 * time.Second, ReadTimeout: time.Hour, WriteTimeout: time.Hour, MaxHeaderBytes: 64 << 10, ErrorLog: log.New(io.Discard, "", 0),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Connection", "close")
			ctx, cancel := context.WithTimeout(r.Context(), time.Hour)
			defer cancel()
			g.forward(w, r.WithContext(ctx), host)
		})}
	srv.SetKeepAlivesEnabled(false)
	srv.Serve(single)
}

// Reject ambiguous framing before net/http normalizes duplicate lengths or
// drops Content-Length in favor of Transfer-Encoding.
func framed(c net.Conn) (io.Reader, error) {
	b := bufio.NewReaderSize(c, 64<<10)
	var head bytes.Buffer
	length, transfer := false, false
	bad := errors.New("invalid framing")
	for {
		line, err := b.ReadSlice('\n')
		if err != nil || head.Len()+len(line) > 64<<10 || !bytes.HasSuffix(line, []byte("\r\n")) || line[0] == ' ' || line[0] == '\t' {
			return nil, bad
		}
		head.Write(line)
		if len(line) == 2 {
			break
		}
		name, _, _ := strings.Cut(string(line), ":")
		switch strings.ToLower(name) {
		case "content-length":
			if length || transfer {
				return nil, bad
			}
			length = true
		case "transfer-encoding":
			if length || transfer {
				return nil, bad
			}
			transfer = true
		}
	}
	return io.MultiReader(&head, b), nil
}

type oneConn struct {
	net.Conn
	reader   io.Reader
	accepted bool
	done     chan struct{}
}

func (c *oneConn) Read(b []byte) (int, error) { return c.reader.Read(b) }
func (c *oneConn) Addr() net.Addr             { return c.LocalAddr() }
func (c *oneConn) Accept() (net.Conn, error) {
	if c.accepted {
		<-c.done
		return nil, net.ErrClosed
	}
	c.accepted = true
	return c, nil
}

func (c *oneConn) Close() error {
	select {
	case <-c.done:
	default:
		close(c.done)
	}
	return c.Conn.Close()
}
