package secrets

import (
	"agent-proxy/internal/config"
	"context"
	"crypto/tls"
	"os"
	"strings"
)

func Certificate(ctx context.Context, path string, key config.SecretSource) (tls.Certificate, error) {
	cert, err := os.ReadFile(path)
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
