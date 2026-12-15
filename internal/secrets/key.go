// Package secrets resolves host-owned GitHub App signing keys.
package secrets

import (
	"agent-proxy/internal/config"
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"os"
)

const maxKey = 64 << 10

var invalid = errors.New("invalid github.private_key RSA PEM")

func Key(ctx context.Context, s config.KeySource) (*rsa.PrivateKey, error) {
	if !s.Valid() {
		return nil, invalid
	}
	var data []byte
	switch {
	case s.File != "":
		f, err := os.Open(s.File)
		if err != nil {
			return nil, errors.New("github.private_key file unavailable")
		}
		defer f.Close()
		data, err = io.ReadAll(io.LimitReader(f, maxKey+1))
		if err != nil {
			return nil, invalid
		}
	case s.Env != "":
		data = []byte(os.Getenv(s.Env))
	default:
		return nil, errors.New("github.private_key provider unavailable")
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
