package database

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"net/netip"
	"os"
	"testing"
	"time"

	"agent-proxy/internal/config"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
)

// Exercise pgx's actual PostgreSQL SSL negotiation over an in-memory
// connection. The test resolver returns an IP absent from the certificate.
func TestPinnedTLS(t *testing.T) {
	fixture := httptest.NewTLSServer(nil)
	cert := fixture.Certificate()
	fixture.Close()
	ca := t.TempDir() + "/root.pem"
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DB_TEST_SECRET", "synthetic")
	for _, host := range []string{cert.DNSNames[0], "wrong.invalid"} {
		t.Run(host, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			client, server := net.Pipe()
			defer client.Close()
			defer server.Close()
			deadline, _ := ctx.Deadline()
			client.SetDeadline(deadline)
			server.SetDeadline(deadline)
			result := make(chan error, 1)
			go func() {
				defer server.Close()
				backend := pgproto3.NewBackend(server, server)
				req, e := backend.ReceiveStartupMessage()
				if _, ok := req.(*pgproto3.SSLRequest); e != nil || !ok {
					result <- errors.New("missing SSL request")
					return
				}
				if _, e = io.WriteString(server, "S"); e != nil {
					result <- e
					return
				}
				conn := tls.Server(server, fixture.TLS)
				if e = conn.HandshakeContext(ctx); e != nil {
					result <- e
					return
				}
				if conn.ConnectionState().ServerName != host {
					result <- errors.New("incorrect SNI")
					return
				}
				backend = pgproto3.NewBackend(conn, conn)
				if _, e = backend.ReceiveStartupMessage(); e != nil {
					result <- e
					return
				}
				backend.Send(&pgproto3.AuthenticationOk{})
				backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
				result <- backend.Flush()
			}()
			lookups, dials := 0, 0
			lookup := func(context.Context, string, string) ([]netip.Addr, error) {
				lookups++
				return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
			}
			dial := func(_ context.Context, network, addr string) (net.Conn, error) {
				dials++
				if network != "tcp4" || addr != "10.0.0.5:5432" {
					t.Error("unpinned dial")
				}
				return client, nil
			}
			r := config.Resource{Host: host, UpstreamPort: 5432, CA: ca, Role: "reader", Database: "app", Secret: config.SecretSource{Env: "DB_TEST_SECRET"}}
			c := upstreamConfig(ctx, r, nil, lookup, dial)
			if c == nil {
				t.Fatal("config rejected")
			}
			pg, e := pgconn.ConnectConfig(ctx, c)
			if pg != nil {
				pg.Close(ctx)
			}
			serverErr := <-result
			if host == "wrong.invalid" {
				if _, ok := errors.AsType[x509.HostnameError](e); !ok || serverErr == nil {
					t.Fatal("expected hostname rejection", e, serverErr)
				}
			} else if e != nil || serverErr != nil {
				t.Fatal(e, serverErr)
			}
			if lookups != 1 || dials != 1 {
				t.Fatal("unexpected fallback")
			}
		})
	}
}
