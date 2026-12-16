package config

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// GitHubAuth is present only for v3 personal credentials.
type GitHubAuth struct {
	GH    bool
	Token SecretSource
}

func (a *GitHubAuth) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!str" && n.Value == "gh" {
		a.GH = true
		return nil
	}
	if n.Kind != yaml.MappingNode || len(n.Content) != 2 || n.Content[0].Value != "token" {
		return invalidYAML
	}
	return a.Token.UnmarshalYAML(n.Content[1])
}

type GitHub struct {
	Auth            *GitHubAuth
	ExpectedAccount *string `yaml:"expected_account"`
	Cert            string
	Key             SecretSource
	ClientToken     SecretSource `yaml:"client_token"`
	AppID           int64        `yaml:"app_id"`
	InstallationID  int64        `yaml:"installation_id"`
	PrivateKey      SecretSource `yaml:"private_key"`
	Repositories    []string
	Permissions     map[string]string
}

var (
	ownerName = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,37}[a-zA-Z0-9])?$`)
	repoName  = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,100}$`)
)

func (g *GitHub) validate() error {
	if g.Auth != nil {
		if account := g.ExpectedAccount; account != nil && (!ownerName.MatchString(*account) || strings.Contains(*account, "--")) {
			return errors.New("invalid github.expected_account login")
		}
		if g.Permissions == nil {
			g.Permissions = map[string]string{"contents": "read", "issues": "read", "pull_requests": "read"}
		}
		if sameSource(g.Key, g.Auth.Token) {
			return errors.New("github requires separate TLS and upstream credentials")
		}
	} else if g.ExpectedAccount != nil || g.AppID <= 0 || g.InstallationID <= 0 || !g.PrivateKey.Valid() {
		return errors.New("github requires positive app_id, installation_id and one valid private_key source")
	}
	if sameSource(g.Key, g.PrivateKey) || !g.Key.Valid() || !g.ClientToken.Valid() || !validPath(g.Cert) {
		return errors.New("invalid github credentials")
	}
	paths := []string{g.Cert, g.Key.File, g.ClientToken.File}
	if g.PrivateKey.File != "" {
		paths = append(paths, g.PrivateKey.File)
	}
	seen := map[string]bool{}
	for _, p := range paths {
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if !validPath(p) || err != nil || seen[abs] {
			return errors.New("github requires distinct cert, key, client_token and private_key files")
		}
		seen[abs] = true
	}
	if len(g.Permissions) == 0 {
		return errors.New("github.permissions required")
	}
	for k, v := range g.Permissions {
		switch k {
		case "issues":
			if g.Auth != nil {
				break
			}
			fallthrough
		case "contents", "pull_requests":
			if v == "write" {
				continue
			}
		case "checks", "actions":
			if g.Auth != nil {
				return errors.New("unsupported github.permissions key")
			}
		default:
			return errors.New("unsupported github.permissions key")
		}
		if v != "read" {
			return errors.New("invalid github.permissions level")
		}
	}
	if len(g.Repositories) < 1 || len(g.Repositories) > 500 {
		return errors.New("github.repositories requires 1–500 repositories")
	}
	clear(seen)
	var owner string
	for i, s := range g.Repositories {
		o, r, _ := strings.Cut(s, "/")
		if !ownerName.MatchString(o) || strings.Contains(o, "--") || !repoName.MatchString(r) || r == "." || r == ".." || strings.HasSuffix(strings.ToLower(r), ".git") {
			return errors.New("invalid github.repositories name")
		}
		s = strings.ToLower(s)
		o = strings.ToLower(o)
		if seen[s] || i > 0 && o != owner {
			return errors.New("github.repositories requires unique names under one owner")
		}
		owner = o
		seen[s] = true
		g.Repositories[i] = s
	}
	return nil
}

// Include gh's potential plaintext login in the same reference and
// provisioning checks as explicitly configured host credentials.
func (g *GitHub) upstreamSource() SecretSource {
	if g.Auth == nil {
		return g.PrivateKey
	}
	if !g.Auth.GH {
		return g.Auth.Token
	}
	dir := os.Getenv("GH_CONFIG_DIR")
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return SecretSource{}
		}
		dir = filepath.Join(base, "gh")
	}
	// The gh helper runs with its working directory set to /.
	return SecretSource{File: filepath.Join("/", dir, "hosts.yml")}
}
