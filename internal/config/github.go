package config

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
)

type GitHub struct {
	Cert, Key      string
	ClientToken    string    `yaml:"client_token"`
	AppID          int64     `yaml:"app_id"`
	InstallationID int64     `yaml:"installation_id"`
	PrivateKey     KeySource `yaml:"private_key"`
	Repositories   []string
	Permissions    map[string]string
}

type KeySource struct {
	File, Env string
	Keyring   *struct{ Service, Account string }
	AWS       *struct {
		SecretID string `yaml:"secret_id"`
		Region   string
	} `yaml:"aws_secrets_manager"`
	GCP *struct{ Project, Secret, Version string } `yaml:"gcp_secret_manager"`
}

var (
	ownerName  = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,37}[a-zA-Z0-9])?$`)
	repoName   = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,100}$`)
	variable   = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.@-]{0,127}$`)
	awsID      = regexp.MustCompile(`^[a-zA-Z0-9/][a-zA-Z0-9_+=.@:/-]{0,511}$`)
	region     = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]+$`)
	project    = regexp.MustCompile(`^([a-z][a-z0-9-]{4,28}[a-z0-9]|[0-9]{1,20})$`)
	secretName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,254}$`)
	version    = regexp.MustCompile(`^(latest|[1-9][0-9]{0,18})$`)
)

func (k KeySource) Valid() bool {
	n := 0
	for _, set := range []bool{k.File != "", k.Env != "", k.Keyring != nil, k.AWS != nil, k.GCP != nil} {
		if set {
			n++
		}
	}
	if n != 1 {
		return false
	}
	switch {
	case k.Keyring != nil:
		return identifier.MatchString(k.Keyring.Service) && identifier.MatchString(k.Keyring.Account)
	case k.AWS != nil:
		return awsID.MatchString(k.AWS.SecretID) && region.MatchString(k.AWS.Region)
	case k.GCP != nil:
		return project.MatchString(k.GCP.Project) && secretName.MatchString(k.GCP.Secret) && version.MatchString(k.GCP.Version)
	case k.Env != "":
		return variable.MatchString(k.Env)
	default:
		return validPath(k.File)
	}
}

func validPath(s string) bool { return strings.TrimSpace(s) != "" && !strings.ContainsRune(s, 0) }
func (g *GitHub) validate() error {
	if g.AppID <= 0 || g.InstallationID <= 0 || !g.PrivateKey.Valid() {
		return errors.New("github requires positive app_id, installation_id and one valid private_key source")
	}
	paths := []string{g.Cert, g.Key, g.ClientToken}
	if g.PrivateKey.File != "" {
		paths = append(paths, g.PrivateKey.File)
	}
	seen := map[string]bool{}
	for _, p := range paths {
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
