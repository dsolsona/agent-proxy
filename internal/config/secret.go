package config

import (
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

type SecretSource struct {
	File, Env string
	Keyring   *struct{ Service, Account string }
	AWS       *struct {
		SecretID string `yaml:"secret_id"`
		Region   string
	} `yaml:"aws_secrets_manager"`
	GCP *struct{ Project, Secret, Version string } `yaml:"gcp_secret_manager"`
}

var (
	variable   = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.@-]{0,127}$`)
	awsID      = regexp.MustCompile(`^[a-zA-Z0-9/][a-zA-Z0-9_+=.@:/-]{0,511}$`)
	region     = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]+$`)
	project    = regexp.MustCompile(`^([a-z][a-z0-9-]{4,28}[a-z0-9]|[0-9]{1,20})$`)
	secretName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,254}$`)
	version    = regexp.MustCompile(`^(latest|[1-9][0-9]{0,18})$`)
)

func (k SecretSource) Valid() bool {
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

// Count keys before decoding so an empty second source cannot be ignored.
func (s *SecretSource) UnmarshalYAML(n *yaml.Node) error {
	type raw SecretSource
	if n.Kind != yaml.MappingNode || len(n.Content) != 2 {
		return invalidYAML
	}
	if key := n.Content[0].Value; (key == "env" || key == "file") && n.Content[1].ShortTag() != "!!str" {
		return invalidYAML
	}
	data, err := yaml.Marshal(n)
	if err != nil || strict(data, (*raw)(s)) != nil || !s.Valid() {
		return invalidYAML
	}
	return nil
}
