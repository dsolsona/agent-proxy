package database

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"agent-proxy/internal/config"
	"agent-proxy/internal/secrets"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
)

func authenticate(b *pgproto3.Backend, r config.Resource, password string) map[string]string {
	b.SetMaxBodyLen(8192)
	msg, err := b.ReceiveStartupMessage()
	start, ok := msg.(*pgproto3.StartupMessage)
	if err != nil || !ok || start.ProtocolVersion != pgproto3.ProtocolVersion30 || start.Parameters["user"] != r.Role || start.Parameters["database"] != r.Database {
		return nil
	}
	params := make(map[string]string)
	for key, value := range start.Parameters {
		switch key {
		case "user", "database":
		case "application_name":
			if len(value) > 63 || !utf8.ValidString(value) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
				return nil
			}
			params[key] = value
		case "client_encoding":
			switch strings.ToUpper(value) {
			case "UTF8", "UTF-8", "LATIN1":
				params[key] = value
			default:
				return nil
			}
		default:
			return nil
		}
	}
	b.Send(&pgproto3.AuthenticationCleartextPassword{})
	if b.Flush() != nil {
		return nil
	}
	msg, err = b.Receive()
	pass, ok := msg.(*pgproto3.PasswordMessage)
	if err != nil || !ok || subtle.ConstantTimeCompare([]byte(pass.Password), []byte(password)) != 1 {
		return nil
	}
	return params
}

func password(ctx context.Context, r config.Resource) string {
	data, err := secrets.Resolve(ctx, r.Secret)
	if err != nil || strings.ContainsRune(string(data), 0) {
		return ""
	}
	if r.LegacyFile {
		return strings.TrimSpace(string(data))
	}
	return string(data)
}

func upstreamConfig(ctx context.Context, r config.Resource, params map[string]string,
	lookup func(context.Context, string, string) ([]netip.Addr, error),
	dial func(context.Context, string, string) (net.Conn, error)) *pgconn.Config {
	secret := password(ctx, r)
	if secret == "" {
		return nil
	}
	var pool *x509.CertPool
	if !r.SystemRoots {
		pem, err := secrets.ReadPEM(r.CA)
		pool = x509.NewCertPool()
		if err != nil || !pool.AppendCertsFromPEM(pem) {
			return nil
		}
	}
	target := r.Server
	identity := target.Addr().String()
	if r.Host != "" {
		ips, err := lookup(ctx, "ip4", r.Host+".")
		if err != nil {
			return nil
		}
		target = pin(ips, r.UpstreamPort, r.Excluded)
		identity = r.Host
	}
	if !config.Endpoint(target) {
		return nil
	}
	// libpq environment options can add hosts, service files or alternate authentication.
	for _, pair := range os.Environ() {
		if strings.HasPrefix(pair, "PG") {
			return nil
		}
	}
	c, err := pgconn.ParseConfig("host=127.0.0.1 sslmode=disable password=unused")
	if err != nil {
		return nil
	}
	c.Host = target.Addr().String()
	c.Port = target.Port()
	c.RuntimeParams = params
	c.User = r.Role
	c.Database = r.Database
	c.Password = secret
	c.TLSConfig = &tls.Config{RootCAs: pool, ServerName: identity}
	c.Fallbacks = nil
	c.DialFunc = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dial(ctx, "tcp4", target.String())
	}
	return c
}

func upstream(ctx context.Context, r config.Resource, params map[string]string) *pgconn.HijackedConn {
	c := upstreamConfig(ctx, r, params, net.DefaultResolver.LookupNetIP, new(net.Dialer).DialContext)
	if c == nil {
		return nil
	}
	pg, err := pgconn.ConnectConfig(ctx, c)
	if err != nil {
		return nil
	}
	if pg.SyncConn(ctx) != nil {
		pg.Close(ctx)
		return nil
	}
	raw, err := pg.Hijack()
	if err != nil {
		pg.Close(ctx)
		return nil
	}
	if raw.TLSConfig == nil {
		raw.Conn.Close()
		return nil
	}
	return raw
}

func (m *Manager) session(ctx context.Context, client net.Conn, name string) {
	r := m.policy.Resources[name]
	client.SetDeadline(time.Now().Add(20 * time.Second))
	b := pgproto3.NewBackend(client, client)
	params := authenticate(b, r, m.password)
	if params == nil {
		m.log.Warn("deny", "resource", name)
		return
	}
	setup, cancel := context.WithTimeout(ctx, 10*time.Second)
	raw := upstream(setup, r, params)
	cancel()
	if raw == nil {
		m.log.Warn("upstream unavailable", "resource", name)
		return
	}
	defer raw.Conn.Close()
	stop := context.AfterFunc(ctx, func() { raw.Conn.Close() })
	defer stop()
	b.Send(&pgproto3.AuthenticationOk{})
	for key, value := range raw.ParameterStatuses {
		b.Send(&pgproto3.ParameterStatus{Name: key, Value: value})
	}
	b.Send(&pgproto3.ReadyForQuery{TxStatus: raw.TxStatus})
	if b.Flush() != nil {
		return
	}
	m.log.Info("allow", "resource", name)
	client.SetDeadline(time.Time{})
	done := make(chan struct{})
	go func() { io.Copy(raw.Conn, client); raw.Conn.Close(); close(done) }()
	io.Copy(client, raw.Conn)
	client.Close()
	raw.Conn.Close()
	<-done
}

// DNS may name private databases, but never a loopback listener or special address.
func pin(ips []netip.Addr, port uint16, excluded netip.AddrPort) netip.AddrPort {
	var first netip.AddrPort
	for i, ip := range ips {
		a := netip.AddrPortFrom(ip.Unmap(), port)
		if a == excluded || !config.Endpoint(a) || a.Addr().IsLoopback() {
			return netip.AddrPort{}
		}
		if i == 0 {
			first = a
		}
	}
	return first
}
