// Package secrets resolves bounded host credentials.
package secrets

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"

	"agent-proxy/internal/config"
)

const maxKey = 64 << 10

var invalid = errors.New("invalid github.private_key RSA PEM")

func Key(ctx context.Context, s config.SecretSource) (*rsa.PrivateKey, error) {
	data, err := Resolve(ctx, s)
	if err != nil {
		return nil, err
	}
	return parse(data)
}

func parse(data []byte) (*rsa.PrivateKey, error) {
	if len(data) > maxKey || !bytes.HasPrefix(data, []byte("-----BEGIN ")) {
		return nil, invalid
	}
	block, rest := pem.Decode(data)
	if block == nil || len(bytes.TrimSpace(rest)) != 0 || len(block.Headers) != 0 {
		return nil, invalid
	}
	var key *rsa.PrivateKey
	switch block.Type {
	case "RSA PRIVATE KEY":
		key, _ = x509.ParsePKCS1PrivateKey(block.Bytes)
	case "PRIVATE KEY":
		v, _ := x509.ParsePKCS8PrivateKey(block.Bytes)
		key, _ = v.(*rsa.PrivateKey)
	}
	if key == nil || key.N.BitLen() < 2048 || key.Validate() != nil {
		return nil, invalid
	}
	return key, nil
}
