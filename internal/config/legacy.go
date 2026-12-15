package config

import (
	"bytes"
	"errors"
	"io"

	"go.yaml.in/yaml/v3"
)

var invalidYAML = errors.New("invalid configuration structure")

func document(r io.Reader) (*yaml.Node, error) {
	d := yaml.NewDecoder(r)
	var doc yaml.Node
	if d.Decode(&doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode || d.Decode(new(yaml.Node)) != io.EOF {
		return nil, invalidYAML
	}
	return doc.Content[0], nil
}

func strict(n *yaml.Node, v any) error {
	b, err := yaml.Marshal(n)
	if err != nil {
		return invalidYAML
	}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if d.Decode(v) != nil {
		return invalidYAML
	}
	return nil
}

// Convert only the legacy scalar fields. Never allow v2 mappings here.
func legacy(root *yaml.Node) (Config, error) {
	for i := 0; i < len(root.Content); i += 2 {
		mode, section := root.Content[i].Value, root.Content[i+1]
		if section.Kind != yaml.MappingNode {
			continue
		}
		for j := 0; j < len(section.Content); j += 2 {
			field, value := section.Content[j].Value, section.Content[j+1]
			switch mode + "." + field {
			case "cloud.key", "cloud.token", "cloud.password", "github.key", "github.client_token", "kube.key", "kube.token", "mcp.token", "postgres.control", "postgres.password":
				if !wrap(value, "file") {
					return Config{}, invalidYAML
				}
			case "postgres.resources":
				if !legacyResources(value) {
					return Config{}, invalidYAML
				}
			}
		}
	}
	var c Config
	if strict(root, &c) != nil || c.Version != 1 {
		return Config{}, invalidYAML
	}
	if c.Postgres != nil {
		for name, r := range c.Postgres.Resources {
			r.LegacyFile = r.Secret.File != ""
			c.Postgres.Resources[name] = r
		}
	}
	return c, c.validate()
}

func wrap(n *yaml.Node, kind string) bool {
	if n.Kind != yaml.ScalarNode || n.ShortTag() == "!!null" {
		return false
	}
	old := *n
	*n = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str", Value: kind}, &old}}
	return true
}

func legacyResources(resources *yaml.Node) bool {
	if resources.Kind != yaml.MappingNode {
		return false
	}
	for i := 1; i < len(resources.Content); i += 2 {
		resource := resources.Content[i]
		if resource.Kind != yaml.MappingNode {
			return false
		}
		for j := 0; j < len(resource.Content); j += 2 {
			key, value := resource.Content[j], resource.Content[j+1]
			var kind string
			switch key.Value {
			case "secret":
				kind = "file"
			case "env":
				key.Value = "secret"
				kind = "env"
			default:
				continue
			}
			if !wrap(value, kind) {
				return false
			}
		}
	}
	return true
}
