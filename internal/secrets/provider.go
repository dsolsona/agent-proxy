package secrets

import (
	"bytes"
	"context"
	"crypto/rsa"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"agent-proxy/internal/config"
)

type boundedOutput struct{ buf bytes.Buffer }

func (b *boundedOutput) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > maxKey {
		return 0, invalid
	}
	return b.buf.Write(p)
}

func provider(ctx context.Context, s config.KeySource, dirs ...string) (*rsa.PrivateKey, error) {
	if !s.Valid() {
		return nil, invalid
	}
	var name string
	var args []string
	switch {
	case s.AWS != nil:
		name = "aws"
		args = []string{"secretsmanager", "get-secret-value", "--secret-id", s.AWS.SecretID, "--region", s.AWS.Region, "--query", "SecretString", "--output", "text", "--no-cli-pager"}
	case s.GCP != nil:
		name = "gcloud"
		args = []string{"secrets", "versions", "access", s.GCP.Version, "--project", s.GCP.Project, "--secret", s.GCP.Secret, "--quiet"}
	case s.Keyring != nil:
		name = "secret-tool"
		args = []string{"lookup", "service", s.Keyring.Service, "account", s.Keyring.Account}
	default:
		return nil, errors.New("github.private_key provider unavailable")
	}
	var path string
	for _, d := range dirs {
		if p, err := exec.LookPath(filepath.Join(d, name)); err == nil {
			path = p
			break
		}
	}
	if path == "" {
		return nil, errors.New("github.private_key requires " + name)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = time.Second
	// Retain host identity settings, with a fixed executable search path.
	for _, e := range os.Environ() {
		key, _, _ := strings.Cut(e, "=")
		switch strings.ToUpper(key) {
		case "PATH", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "BASH_ENV", "ENV", "PYTHONPATH", "PYTHONHOME":
			continue
		}
		cmd.Env = append(cmd.Env, e)
	}
	cmd.Env = append(cmd.Env, "PATH=/usr/local/bin:/usr/bin:/bin")
	var out boundedOutput
	cmd.Stdout = &out
	if cmd.Run() != nil {
		return nil, errors.New("github.private_key lookup failed via " + name)
	}
	return parse(out.buf.Bytes())
}
