package secrets

import (
	"context"
	"crypto/tls"
	"io"
	"strings"

	"agent-proxy/internal/config"
)

func Certificate(ctx context.Context, path string, key config.SecretSource) (tls.Certificate, error) {
	cert, err := ReadPEM(path)
	if err != nil {
		return tls.Certificate{}, unavailable
	}
	data, err := Resolve(ctx, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	pair, err := tls.X509KeyPair(cert, data)
	if err != nil {
		return tls.Certificate{}, unavailable
	}
	return pair, nil
}

func ValidBearer(token string) bool {
	return token != "" && strings.IndexFunc(token, func(r rune) bool { return r < 33 || r > 126 }) < 0
}

// ReadPEM applies the same regular-file requirement to public certificates and CA bundles.
func ReadPEM(path string) ([]byte, error) {
	f, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, unavailable
	}
	return data, nil
}
