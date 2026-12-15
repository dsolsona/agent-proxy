package config

import (
	"errors"
	"io"
	"net/netip"
	"path/filepath"
	"reflect"

	"go.yaml.in/yaml/v3"
)

type section[T any] struct {
	Listen   netip.AddrPort
	Peer     netip.Addr
	Settings T `yaml:",inline"`
}
type daemon struct {
	Version  int
	Worker   string
	HTTP     *section[Policy]
	Cloud    *section[Cloud]
	Kube     *section[Kube]
	Postgres *section[Postgres]
	MCP      *section[MCP]
	GitHub   *section[GitHub]
}

// ReadDaemon checks a single document without opening sockets or secrets.
func ReadDaemon(r io.Reader) ([]Config, error) {
	root, err := document(r)
	if err != nil || !explicit(root) {
		return nil, invalidYAML
	}
	var header struct{ Version int }
	if root.Decode(&header) != nil {
		return nil, invalidYAML
	}
	var modes []Config
	switch header.Version {
	case 1:
		c, err := legacy(root)
		if err != nil {
			return nil, err
		}
		modes = []Config{c}
	case 2:
		var d daemon
		if err := strict(root, &d); err != nil {
			return nil, err
		}
		if s := d.HTTP; s != nil {
			modes = append(modes, Config{Listen: s.Listen, Peer: s.Peer, HTTP: s.Settings})
		}
		if s := d.Cloud; s != nil {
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
			modes = append(modes, Config{Listen: s.Listen, Peer: s.Peer, GitHub: &s.Settings})
		}
		if len(modes) == 0 {
			return nil, errors.New("at least one listener required")
		}
		for i := range modes {
			modes[i].Version, modes[i].Worker = d.Version, d.Worker
			if err := modes[i].validate(); err != nil {
				return nil, err
			}
		}
	default:
		return nil, errors.New("expected version 1 or 2")
	}
	if err := conflicts(modes); err != nil {
		return nil, err
	}
	return modes, nil
}

// Nulls and YAML merge keys could silently disable or override a policy.
func explicit(n *yaml.Node) bool {
	if n.Kind == yaml.AliasNode || n.ShortTag() == "!!null" || n.ShortTag() == "!!merge" {
		return false
	}
	for _, child := range n.Content {
		if !explicit(child) {
			return false
		}
	}
	return true
}

func conflicts(modes []Config) error {
	var listeners, targets []netip.AddrPort
	var clients, host []SecretSource
	var certificates []string
	for _, c := range modes {
		listeners = append(listeners, c.Listen)
		if g := c.GitHub; g != nil {
			certificates = append(certificates, g.Cert)
			clients = append(clients, g.ClientToken)
			host = append(host, g.Key, g.PrivateKey)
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
			if sameSource(s, other) {
				return errors.New("client credential source reused")
			}
		}
		host = append(host, s)
	}
	// A PEM file can contain both a public certificate and a private key.
	// Never provision a certificate path that also supplies a secret.
	for _, path := range certificates {
		for _, s := range host {
			if sameSource(SecretSource{File: path}, s) {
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
