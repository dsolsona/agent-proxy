package secrets

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"agent-proxy/internal/config"
)

const maxSecret = 64 << 10

var unavailable = errors.New("secret unavailable")

func Resolve(ctx context.Context, s config.SecretSource) ([]byte, error) {
	if ctx.Err() != nil || !s.Valid() {
		return nil, unavailable
	}
	var data []byte
	switch {
	case s.File != "":
		f, err := os.Open(s.File)
		if err != nil {
			return nil, unavailable
		}
		defer f.Close()
		data, err = io.ReadAll(io.LimitReader(f, maxSecret+1))
		if err != nil {
			return nil, unavailable
		}
	case s.Env != "":
		data = []byte(os.Getenv(s.Env))
	default:
		return provider(ctx, s, "/usr/local/bin", "/usr/bin", "/bin")
	}
	return checked(ctx, data)
}

func checked(ctx context.Context, data []byte) ([]byte, error) {
	if ctx.Err() != nil || len(data) == 0 || len(data) > maxSecret {
		return nil, unavailable
	}
	return data, nil
}

type boundedOutput struct {
	buf   bytes.Buffer
	extra int
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > maxSecret+b.extra {
		return 0, unavailable
	}
	return b.buf.Write(p)
}

func provider(ctx context.Context, s config.SecretSource, dirs ...string) ([]byte, error) {
	if !s.Valid() {
		return nil, unavailable
	}
	var name string
	var args []string
	switch {
	case s.AWS != nil:
		name = "aws"
		args = []string{"secretsmanager", "get-secret-value", "--secret-id", s.AWS.SecretID, "--region", s.AWS.Region, "--query", "SecretString", "--output", "json", "--no-cli-pager"}
	case s.GCP != nil:
		name = "gcloud"
		args = []string{"secrets", "versions", "access", s.GCP.Version, "--project", s.GCP.Project, "--secret", s.GCP.Secret, "--quiet", "--format=get[private](payload.data)"}
	case s.Keyring != nil:
		name = "secret-tool"
		args = []string{"lookup", "service", s.Keyring.Service, "account", s.Keyring.Account}
	default:
		return nil, errors.New("secret provider unavailable")
	}
	var path string
	for _, d := range dirs {
		if p, err := exec.LookPath(filepath.Join(d, name)); err == nil {
			path = p
			break
		}
	}
	if path == "" {
		return nil, errors.New("secret requires " + name)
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
	// Allow JSON escaping and the helper's trailing newline outside the secret limit.
	if s.AWS != nil {
		out.extra = 5*maxSecret + 4
	} else if s.GCP != nil {
		out.extra = base64.URLEncoding.EncodedLen(maxSecret) + 2 - maxSecret
	} else if s.Keyring != nil {
		out.extra = 1
	}
	cmd.Stdout = &out
	if cmd.Run() != nil {
		return nil, errors.New("secret lookup failed via " + name)
	}
	data := out.buf.Bytes()
	if s.AWS != nil {
		var value string
		if json.Unmarshal(data, &value) != nil {
			return nil, unavailable
		}
		data = []byte(value)
	} else if s.GCP != nil {
		// Ask for the encoded payload to avoid the CLI's UTF-8 conversion.
		encoded := strings.TrimRight(string(data), "\r\n")
		encoded = strings.NewReplacer("+", "-", "/", "_").Replace(encoded)
		var err error
		data, err = base64.URLEncoding.Strict().DecodeString(encoded)
		if err != nil {
			return nil, unavailable
		}
	} else if s.Keyring != nil {
		data = bytes.TrimSuffix(data, []byte("\n"))
	}
	return checked(ctx, data)
}

// Refresh executes the configured host-only cloud helper without ambient credentials.
func Refresh(ctx context.Context, path string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.WaitDelay = time.Second
	var out boundedOutput
	cmd.Stdout = &out
	if cmd.Run() != nil {
		return nil, unavailable
	}
	return checked(ctx, out.buf.Bytes())
}
