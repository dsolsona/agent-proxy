package config

import (
	"bytes"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"

	"go.yaml.in/yaml/v3"
)

type section[T any] struct {
	Listen   netip.AddrPort
	Peer     netip.Addr
	Settings T `yaml:",inline"`
}
type daemon[P any] struct {
	Version  int
	Worker   string
	HTTP     *section[Policy]
	Cloud    *section[Cloud]
	Kube     *section[Kube]
	Postgres *section[P]
	MCP      *section[MCP]
	GitHub   *section[GitHub]
}

var invalidYAML = errors.New("invalid configuration structure")

func strict(data []byte, v any) error {
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if d.Decode(v) != nil {
		return invalidYAML
	}
	return nil
}

// ReadDaemon checks a single document without opening sockets or secrets.
// Decode the original bytes both times so YAML re-encoding cannot change
// the schema or the values. Never include decoder diagnostics in errors.
func ReadDaemon(r io.Reader) ([]Config, error) {
	return ReadManaged(r, Defaults{})
}

func ReadManaged(r io.Reader, defaults Defaults) ([]Config, error) {
	var data bytes.Buffer
	d := yaml.NewDecoder(io.TeeReader(r, &data))
	var doc yaml.Node
	if d.Decode(&doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode || d.Decode(new(yaml.Node)) != io.EOF {
		return nil, invalidYAML
	}
	root := doc.Content[0]
	versionNode := field(root, "version")
	var schema int
	if versionNode == nil || versionNode.ShortTag() != "!!int" || versionNode.Decode(&schema) != nil || !explicit(root, schema == 1) {
		return nil, invalidYAML
	}
	var modes []Config
	switch schema {
	case 1:
		var v legacyConfig
		if err := strict(data.Bytes(), &v); err != nil {
			return nil, err
		}
		c, err := v.mode()
		if err != nil {
			return nil, err
		}
		modes = []Config{c}
	case 2, 3:
		var d daemon[Postgres]
		if schema == 3 {
			if !v3Types(root, "", 0) {
				return nil, invalidYAML
			}
			var v daemon[connections]
			if err := strict(data.Bytes(), &v); err != nil {
				return nil, err
			}
			var err error
			d, err = defaults.expand(root, v)
			if err != nil {
				return nil, err
			}
		} else if err := strict(data.Bytes(), &d); err != nil {
			return nil, err
		}
		if s := d.HTTP; s != nil {
			modes = append(modes, Config{Listen: s.Listen, Peer: s.Peer, HTTP: s.Settings})
		}
		if s := d.Cloud; s != nil {
			if s.Settings.Refresh == "" && field(field(root, "cloud"), "refresh") != nil {
				return nil, invalidYAML
			}
			modes = append(modes, Config{Listen: s.Listen, Peer: s.Peer, Cloud: &s.Settings})
		}
		if s := d.Kube; s != nil {
			modes = append(modes, Config{Listen: s.Listen, Peer: s.Peer, Kube: &s.Settings})
		}
		if s := d.Postgres; s != nil {
			modes = append(modes, Config{Listen: s.Listen, Peer: s.Peer, Postgres: &s.Settings})
		}
		if s := d.MCP; s != nil {
			modes = append(modes, Config{Listen: s.Listen, Peer: s.Peer, MCP: &s.Settings})
		}
		if s := d.GitHub; s != nil {
			node := field(root, "github")
			if s.Settings.Auth != nil && (schema != 3 || field(node, "app_id") != nil || field(node, "installation_id") != nil || field(node, "private_key") != nil) {
				return nil, invalidYAML
			}
			modes = append(modes, Config{Listen: s.Listen, Peer: s.Peer, GitHub: &s.Settings})
		}
		if len(modes) == 0 {
			return nil, errors.New("at least one listener required")
		}
		for i := range modes {
			modes[i].Version, modes[i].Worker = d.Version, d.Worker
		}
	default:
		return nil, errors.New("expected version 1, 2 or 3")
	}
	for _, c := range modes {
		if err := c.validate(); err != nil {
			return nil, err
		}
	}
	if err := conflicts(modes, "", sameSource); err != nil {
		return nil, err
	}
	return modes, nil
}

func field(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// yaml.v3 silently truncates floating-point ports and IDs and decodes
// binary keys into field names. Neither has a place in the daemon schema.
func explicit(n *yaml.Node, legacy bool) bool {
	if n.Kind == yaml.AliasNode {
		return legacy
	}
	switch n.ShortTag() {
	case "!!map", "!!seq", "!!str", "!!int", "!!bool":
	default:
		return false
	}
	for _, child := range n.Content {
		if !explicit(child, legacy) {
			return false
		}
	}
	return true
}

// CheckProvisioning repeats reference checks against existing file identities.
// Offline decoding must never stat a host credential.
func CheckProvisioning(modes []Config, clientKey string) error {
	files := map[string]os.FileInfo{}
	stat := func(path string) os.FileInfo {
		if info, ok := files[path]; ok {
			return info
		}
		info, _ := os.Stat(path)
		files[path] = info
		return info
	}
	return conflicts(modes, clientKey, func(a, b SecretSource) bool {
		if sameSource(a, b) {
			return true
		}
		if a.File == "" || b.File == "" {
			return false
		}
		x, y := stat(a.File), stat(b.File)
		return x != nil && y != nil && os.SameFile(x, y)
	})
}

func conflicts(modes []Config, clientKey string, same func(SecretSource, SecretSource) bool) error {
	var listeners, targets []netip.AddrPort
	var clients, host []SecretSource
	var certificates []string
	if clientKey != "" {
		clients = append(clients, SecretSource{File: clientKey})
	}
	for _, c := range modes {
		listeners = append(listeners, c.Listen)
		if g := c.GitHub; g != nil {
			certificates = append(certificates, g.Cert)
			clients = append(clients, g.ClientToken)
			host = append(host, g.Key, g.PrivateKey)
			if g.Auth != nil && !g.Auth.GH {
				host = append(host, g.Auth.Token)
			}
		}
		if k := c.Kube; k != nil {
			certificates = append(certificates, k.Cert, k.Client)
			targets = append(targets, k.Server)
			host = append(host, k.Key, k.Token)
		}
		if g := c.Cloud; g != nil {
			certificates = append(certificates, g.Cert)
			clients = append(clients, g.Password)
			host = append(host, g.Key, g.Token)
		}
		if m := c.MCP; m != nil {
			clients = append(clients, m.Token)
			for _, s := range m.Servers {
				targets = append(targets, s.Address)
			}
		}
		if p := c.Postgres; p != nil {
			clients = append(clients, p.Control, p.Password)
			for _, r := range p.Resources {
				listeners = append(listeners, netip.AddrPortFrom(c.Listen.Addr(), r.Port))
				targets = append(targets, r.Server)
				host = append(host, r.Secret)
			}
		}
	}
	used := map[netip.AddrPort]bool{}
	for _, a := range listeners {
		if used[a] {
			return errors.New("duplicate listener address")
		}
		used[a] = true
	}
	for _, a := range targets {
		if used[a] {
			return errors.New("upstream points to daemon listener")
		}
	}
	for _, s := range clients {
		for _, other := range host {
			if same(s, other) {
				return errors.New("client credential source reused")
			}
		}
		host = append(host, s)
	}
	// A PEM file can contain both a public certificate and a private key.
	// Never provision a certificate path that also supplies a secret.
	for _, path := range certificates {
		for _, s := range host {
			if same(SecretSource{File: path}, s) {
				return errors.New("certificate path reused for a secret")
			}
		}
	}
	return nil
}

func sameSource(a, b SecretSource) bool {
	if a.File != "" && b.File != "" {
		x, err := filepath.Abs(a.File)
		y, e := filepath.Abs(b.File)
		return err != nil || e != nil || x == y
	}
	return reflect.DeepEqual(a, b)
}
