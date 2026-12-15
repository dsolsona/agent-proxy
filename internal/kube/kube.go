// Package kube binds one loopback context to one host-side RBAC identity.
package kube

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"agent-proxy/internal/config"
	"agent-proxy/internal/secrets"
)

func Write(w io.Writer, c config.Config) error {
	if c.Kube == nil {
		return errors.New("kube listener required")
	}
	_, err := fmt.Fprintf(w, `apiVersion: v1
kind: Config
clusters:
- name: "%[1]s"
  cluster:
    server: https://%[2]s
    certificate-authority: "%[1]s-gateway.pem"
contexts:
- name: "%[1]s"
  context:
    cluster: "%[1]s"
    user: "%[1]s"
current-context: "%[1]s"
users:
- name: "%[1]s"
  user:
    client-certificate: "%[1]s.pem"
    client-key: "%[1]s.key"
`, c.Kube.Context, c.Listen)
	return err
}

type gateway struct {
	http.Handler
	transport *http.Transport
}

func (g gateway) Close() { g.transport.CloseIdleConnections() }

func New(c config.Config, l *slog.Logger) (http.Handler, error) {
	k := c.Kube
	pem, err := secrets.ReadPEM(k.CA)
	pool := x509.NewCertPool()
	if err != nil || !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid cluster CA")
	}
	target := &url.URL{Scheme: "https", Host: k.Server.String()}
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: time.Minute, IdleConnTimeout: time.Minute}
	return gateway{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrade := r.Header.Get("Upgrade")
		websocket := strings.EqualFold(upgrade, "websocket") && r.Header.Get("Sec-WebSocket-Protocol") == "v5.channel.k8s.io"
		if r.Host != c.Listen.String() || r.URL.IsAbs() || r.Method == "CONNECT" || len(r.Header.Values("Origin")) != 0 || upgrade != "" && !websocket {
			l.Warn("deny")
			w.WriteHeader(403)
			return
		}
		data, err := secrets.Resolve(r.Context(), k.Token)
		token := strings.TrimSpace(string(data))
		if err != nil || !secrets.ValidBearer(token) {
			l.Warn("unavailable")
			w.WriteHeader(502)
			return
		}
		p := httputil.ReverseProxy{Transport: tr, FlushInterval: -1, ErrorLog: log.New(io.Discard, "", 0),
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(target)
				pr.Out.Header = make(http.Header)
				for _, key := range []string{"Accept", "Content-Type", "If-Match", "If-None-Match"} {
					if v := pr.In.Header.Get(key); v != "" {
						pr.Out.Header.Set(key, v)
					}
				}
				pr.Out.Trailer = nil
				if websocket {
					pr.Out.Header.Set("Connection", "Upgrade")
					pr.Out.Header.Set("Upgrade", "websocket")
					for _, key := range []string{"Sec-WebSocket-Key", "Sec-WebSocket-Version", "Sec-WebSocket-Protocol"} {
						pr.Out.Header.Set(key, r.Header.Get(key))
					}
				}
				pr.Out.Header.Set("Authorization", "Bearer "+token)
			},
			ModifyResponse: func(resp *http.Response) error {
				if resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.StatusCode != http.StatusNotModified {
					return errors.New("redirect denied")
				}
				l.Info("cluster response", "status", resp.StatusCode)
				return nil
			},
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) { l.Warn("unavailable"); w.WriteHeader(502) },
		}
		p.ServeHTTP(w, r)
	}), tr}, nil
}
