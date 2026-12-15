package config

import (
	"bytes"
	"errors"
	"go.yaml.in/yaml/v3"
	"io"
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
				if value.Kind != yaml.MappingNode {
					return Config{}, invalidYAML
				}
				for k := 1; k < len(value.Content); k += 2 {
					r := value.Content[k]
					if r.Kind != yaml.MappingNode {
						return Config{}, invalidYAML
					}
					for l := 0; l < len(r.Content); l += 2 {
						key, v := r.Content[l], r.Content[l+1]
						switch key.Value {
						case "secret":
							if !wrap(v, "file") {
								return Config{}, invalidYAML
							}
						case "env":
							key.Value = "secret"
							if !wrap(v, "env") {
								return Config{}, invalidYAML
							}
						}
					}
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
	return c.validate()
}

func wrap(n *yaml.Node, kind string) bool {
	if n.Kind != yaml.ScalarNode || n.ShortTag() == "!!null" {
		return false
	}
	old := *n
	*n = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str", Value: kind}, &old}}
	return true
}
