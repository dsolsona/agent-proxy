package kube

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"

	"agent-proxy/internal/config"
	"agent-proxy/internal/secrets"
)

// ListenerTLS pins the one local client leaf assigned to this RBAC context.
// It never uses the upstream cluster CA as a client trust root.
func ListenerTLS(ctx context.Context, k config.Kube) (*tls.Config, error) {
	server, err := secrets.Certificate(ctx, k.Cert, k.Key)
	if err != nil || server.Leaf.VerifyHostname("127.0.0.1") != nil {
		return nil, errors.New("invalid local kube gateway certificate or key")
	}
	data, err := os.ReadFile(k.Client)
	if err != nil {
		return nil, errors.New("cannot read local kube client certificate")
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("expected one kube client certificate")
	}
	client, err := x509.ParseCertificate(block.Bytes)
	if err != nil || client.IsCA || client.Equal(server.Leaf) {
		return nil, errors.New("invalid local kube client leaf")
	}
	roots := x509.NewCertPool()
	roots.AddCert(client)
	if _, err := client.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return nil, errors.New("unusable local kube client certificate")
	}
	return &tls.Config{
		Certificates: []tls.Certificate{server},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    roots,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 || !client.Equal(cs.PeerCertificates[0]) {
				return errors.New("unassigned kube client")
			}
			return nil
		},
	}, nil
}
