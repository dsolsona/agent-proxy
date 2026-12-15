package database

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"agent-proxy/internal/config"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
)

func authenticate(b *pgproto3.Backend, r config.Resource, password string) bool {
	b.SetMaxBodyLen(8192)
	msg, err := b.ReceiveStartupMessage()
	start, ok := msg.(*pgproto3.StartupMessage)
	if err != nil || !ok || start.ProtocolVersion != pgproto3.ProtocolVersion30 || start.Parameters["user"] != r.Role || start.Parameters["database"] != r.Database {
		return false
	}
	for key := range start.Parameters {
		switch key {
		case "user", "database", "application_name", "client_encoding":
		default:
			return false
		}
	}
	b.Send(&pgproto3.AuthenticationCleartextPassword{})
	if b.Flush() != nil {
		return false
	}
	msg, err = b.Receive()
	pass, ok := msg.(*pgproto3.PasswordMessage)
	return err == nil && ok && subtle.ConstantTimeCompare([]byte(pass.Password), []byte(password)) == 1
}

func upstream(ctx context.Context, r config.Resource) *pgconn.HijackedConn {
	secret := os.Getenv(r.Env)
	if r.Secret != "" {
		secret = read(r.Secret)
	}
	pem, err := os.ReadFile(r.CA)
	pool := x509.NewCertPool()
	if secret == "" || err != nil || !pool.AppendCertsFromPEM(pem) {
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
	c.Host = r.Server.Addr().String()
	c.Port = r.Server.Port()
	c.User = r.Role
	c.Database = r.Database
	c.Password = secret
	c.TLSConfig = &tls.Config{RootCAs: pool, ServerName: c.Host}
	c.Fallbacks = nil
	c.DialFunc = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp4", r.Server.String())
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
	if !authenticate(b, r, m.password) {
		m.log.Warn("deny", "resource", name)
		return
	}
	setup, cancel := context.WithTimeout(ctx, 10*time.Second)
	raw := upstream(setup, r)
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
