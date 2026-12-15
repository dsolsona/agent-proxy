// Package intercept implements authenticated, fixed-origin HTTPS interception.
package intercept

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"time"

	"agent-proxy/internal/config"
)

func Authorization(password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("ap:"+password))
}

func Authenticate(w http.ResponseWriter, r *http.Request, authorization string) bool {
	headers := r.Header.Values("Proxy-Authorization")
	if len(headers) != 1 || subtle.ConstantTimeCompare([]byte(headers[0]), []byte(authorization)) != 1 {
		w.Header().Set("Proxy-Authenticate", `Basic realm="agent-proxy"`)
		w.WriteHeader(http.StatusProxyAuthRequired)
		return false
	}
	return true
}

func Accept(w http.ResponseWriter, name string, cert *tls.Certificate) *tls.Conn {
	raw, b, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return nil
	}

	raw.SetDeadline(time.Now().Add(15 * time.Second))
	if b.Reader.Buffered() != 0 {
		raw.Close()
		return nil
	}
	io.WriteString(raw, "HTTP/1.1 200 OK\r\n\r\n")
	conn := tls.Server(raw, &tls.Config{GetCertificate: func(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if h.ServerName != name {
			return nil, errors.New("unexpected SNI")
		}
		return cert, nil
	}})
	if conn.Handshake() != nil {
		raw.Close()
		return nil
	}
	return conn
}

func Dial(ctx context.Context, _, addr string) (net.Conn, error) {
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

// ClientPassword reads the dedicated local CONNECT password shared with ap.
func ClientPassword(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", errors.New("proxy password unavailable")
	}
	return Password(data)
}
func Password(data []byte) (string, error) {
	password := strings.TrimSpace(string(data))
	decoded, parseErr := hex.DecodeString(password)
	if parseErr != nil || len(decoded) != 32 {
		return "", errors.New("proxy password requires 32 hex-encoded bytes")
	}
	return password, nil
}
