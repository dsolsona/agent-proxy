package config

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
)

type GitHub struct {
	Cert           string
	Key            SecretSource
	ClientToken    SecretSource `yaml:"client_token"`
	AppID          int64        `yaml:"app_id"`
	InstallationID int64        `yaml:"installation_id"`
	PrivateKey     SecretSource `yaml:"private_key"`
	Repositories   []string
	Permissions    map[string]string
}

var (
	ownerName = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,37}[a-zA-Z0-9])?$`)
	repoName  = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,100}$`)
)

func (g *GitHub) validate() error {
	if g.AppID <= 0 || g.InstallationID <= 0 || !g.PrivateKey.Valid() {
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
		case "contents", "pull_requests", "issues":
			if v == "write" {
				continue
			}
		case "checks", "actions":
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
