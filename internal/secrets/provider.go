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
	"syscall"
	"time"

	"agent-proxy/internal/config"
)

const maxSecret = 64 << 10

var unavailable = errors.New("secret unavailable")

var helperDirs = []string{"/usr/local/bin", "/usr/bin", "/bin"}

func helperPath(name string, dirs []string) string {
	for _, d := range dirs {
		if p, err := exec.LookPath(filepath.Join(d, name)); err == nil {
			return p
		}
	}
	return ""
}

func Resolve(ctx context.Context, s config.SecretSource) ([]byte, error) {
	if ctx.Err() != nil || !s.Valid() {
		return nil, unavailable
	}
	var data []byte
	switch {
	case s.File != "":
		f, err := openRegular(s.File)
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
		if s.Keyring != nil && os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
			return nil, unavailable
		}
		return provider(ctx, s, helperDirs...)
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
	path := helperPath(name, dirs)
	if path == "" {
		return nil, errors.New("secret requires " + name)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = time.Second
	cmd.Env = helperEnv(name)
	var out boundedOutput
	// Budget for JSON or base64 framing. Piped secret-tool output has no
	// terminator, so every byte, including a final LF, belongs to the secret.
	if s.AWS != nil {
		out.extra = 5*maxSecret + 4
	} else if s.GCP != nil {
		out.extra = base64.URLEncoding.EncodedLen(maxSecret) + 2 - maxSecret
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

// Open nonblocking before inspecting the descriptor. A path can be swapped
// for a FIFO between a pathname check and open, including during rotation.
func openRegular(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, unavailable
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, unavailable
	}
	return f, nil
}

// Pass only the selected helper's host identity settings. The daemon may
// hold other listeners' private keys and passwords in its environment.
func helperEnv(name string) []string {
	keys := []string{"HOME", "LANG", "LC_ALL", "LC_CTYPE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"}
	switch name {
	case "gh":
		keys = append(keys, "GH_CONFIG_DIR", "DBUS_SESSION_BUS_ADDRESS", "XDG_RUNTIME_DIR")
	case "secret-tool":
		keys = append(keys, "DBUS_SESSION_BUS_ADDRESS", "XDG_RUNTIME_DIR")
	case "aws":
		keys = append(keys, "AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE",
			"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
			"AWS_ROLE_ARN", "AWS_ROLE_SESSION_NAME", "AWS_WEB_IDENTITY_TOKEN_FILE",
			"AWS_EC2_METADATA_DISABLED", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI",
			"AWS_CONTAINER_CREDENTIALS_FULL_URI", "AWS_CONTAINER_AUTHORIZATION_TOKEN",
			"AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE", "AWS_CA_BUNDLE")
	case "gcloud":
		keys = append(keys, "CLOUDSDK_CONFIG", "CLOUDSDK_ACTIVE_CONFIG_NAME", "CLOUDSDK_CORE_ACCOUNT",
			"CLOUDSDK_AUTH_CREDENTIAL_FILE_OVERRIDE", "CLOUDSDK_AUTH_ACCESS_TOKEN",
			"CLOUDSDK_AUTH_ACCESS_TOKEN_FILE", "CLOUDSDK_AUTH_IMPERSONATE_SERVICE_ACCOUNT",
			"GOOGLE_APPLICATION_CREDENTIALS")
	}
	env := []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	for _, key := range keys {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}

// GeneratedKeyring mutates only random, per-initialization accounts.
// A nil value removes an item during rollback.
func GeneratedKeyring(ctx context.Context, s config.SecretSource, value []byte) error {
	if !s.Valid() || s.Keyring == nil || s.Keyring.Service != "agent-proxy" || !strings.HasPrefix(s.Keyring.Account, "generated.") {
		return unavailable
	}
	args := []string{"store", "--label=agent-proxy"}
	if value == nil {
		args = []string{"clear"}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	path := helperPath("secret-tool", helperDirs)
	if path == "" || os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		return unavailable
	}
	cmd := exec.CommandContext(ctx, path, append(args, "service", s.Keyring.Service, "account", s.Keyring.Account)...)
	cmd.Env = helperEnv("secret-tool")
	cmd.Stdin = bytes.NewReader(value)
	cmd.WaitDelay = time.Second
	if cmd.Run() != nil {
		return unavailable
	}
	if value != nil {
		got, err := Resolve(ctx, s)
		if err != nil || !bytes.Equal(got, value) {
			return unavailable
		}
	}
	return nil
}

// GitHubLogin reads only the daemon's stored github.com login. In particular,
// gh gives environment tokens precedence over stored credentials.
func GitHubLogin(ctx context.Context) ([]byte, error) {
	return githubLogin(ctx, helperDirs)
}

func githubLogin(ctx context.Context, dirs []string) ([]byte, error) {
	path := helperPath("gh", dirs)
	if path == "" {
		return nil, errors.New("github.auth requires gh")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "auth", "token", "--hostname", "github.com")
	cmd.Dir = "/"
	cmd.WaitDelay = time.Second
	cmd.Env = append(helperEnv("gh"), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "GH_NO_EXTENSION_UPDATE_NOTIFIER=1")
	var out boundedOutput
	cmd.Stdout = &out
	if cmd.Run() != nil {
		return nil, errors.New("github.com login unavailable")
	}
	return checked(ctx, out.buf.Bytes())
}
