package config

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

func StateDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(base) {
		return "", errors.New("absolute user config directory required")
	}
	return filepath.Join(base, "agent-proxy"), nil
}

// Defaults selects storage for omitted local credentials only.
type Defaults struct {
	operator      string
	KeyringPrefix string
	Generated     map[string]SecretSource
}

func (d Defaults) local(s *SecretSource, name string) {
	if *s != (SecretSource{}) {
		return
	}
	s.File = d.operator + "/" + name
	if d.KeyringPrefix != "" {
		*s = SecretSource{Keyring: &struct{ Service, Account string }{"agent-proxy", d.KeyringPrefix + "." + name}}
	}
	if d.Generated != nil {
		d.Generated[name] = *s
	}
}

type connections struct {
	Control, Password SecretSource
	Idle              time.Duration
	Connections       map[string]struct {
		Host, Database, User string
		CA                   *string
		Password             SecretSource
		Port                 *uint16
		LocalPort            *uint16 `yaml:"local_port"`
		Always               bool
	}
}

func address[T any](s *section[T], node *yaml.Node, port uint16) {
	if s == nil {
		return
	}
	loop := netip.MustParseAddr("127.0.0.1")
	if field(node, "listen") == nil {
		s.Listen = netip.AddrPortFrom(loop, port)
	}
	if field(node, "peer") == nil {
		s.Peer = loop
	}
}

func (d Defaults) expand(root *yaml.Node, v daemon[connections]) (daemon[Postgres], error) {
	out := daemon[Postgres]{Version: 3, Worker: v.Worker, HTTP: v.HTTP, Cloud: v.Cloud, Kube: v.Kube, MCP: v.MCP, GitHub: v.GitHub}
	base, err := StateDir()
	// Foreground policies with all credentials supplied need no HOME.
	if d.Generated == nil {
		d.Generated = map[string]SecretSource{}
	}
	d.operator = filepath.Join(base, "operator")
	if field(root, "worker") == nil {
		out.Worker = "local"
	}
	address(v.HTTP, field(root, "http"), 3128)
	address(v.Cloud, field(root, "cloud"), 3130)
	address(v.Kube, field(root, "kube"), 3131)
	address(v.Postgres, field(root, "postgres"), 3132)
	address(v.MCP, field(root, "mcp"), 3133)
	address(v.GitHub, field(root, "github"), 3134)
	if s := v.HTTP; s != nil && s.Settings.Ports == nil {
		s.Settings.Ports = []uint16{80, 443}
	}
	pair := func(mode string, cert *string, key *SecretSource) error {
		if field(field(root, mode), "cert") == nil {
			if *key != (SecretSource{}) {
				return invalidYAML
			}
			*cert = d.operator + "/" + mode + ".pem"
			d.local(key, mode+".key")
		} else if !key.Valid() {
			return invalidYAML
		}
		return nil
	}
	if s := v.Cloud; s != nil {
		c := &s.Settings
		if err := pair("cloud", &c.Cert, &c.Key); err != nil {
			return out, err
		}
		d.local(&c.Password, "cloud.password")
	}
	if s := v.GitHub; s != nil {
		g := &s.Settings
		if err := pair("github", &g.Cert, &g.Key); err != nil {
			return out, err
		}
		d.local(&g.ClientToken, "github.password")
	}
	if s := v.Kube; s != nil {
		k := &s.Settings
		if err := pair("kube", &k.Cert, &k.Key); err != nil {
			return out, err
		}
		if field(field(root, "kube"), "client") == nil {
			k.GenerateClient = true
			k.Client = d.operator + "/client.pem"
		}
	}
	if s := v.MCP; s != nil {
		d.local(&s.Settings.Token, "mcp.token")
	}
	if s := v.Postgres; s != nil {
		p := Postgres{First: 15432, Last: 16431, Idle: s.Settings.Idle, Control: s.Settings.Control, Password: s.Settings.Password, Resources: map[string]Resource{}}
		d.local(&p.Control, "postgres.control")
		d.local(&p.Password, "postgres.password")
		for name, c := range s.Settings.Connections {
			if !ValidHost(c.Host) || c.Port != nil && *c.Port == 0 || c.LocalPort != nil && *c.LocalPort == 0 {
				return out, errors.New("invalid postgres host or port")
			}
			port := uint16(5432)
			if c.Port != nil {
				port = *c.Port
			}
			r := Resource{Database: c.Database, Role: c.User, Always: c.Always, Secret: c.Password, SystemRoots: c.CA == nil}
			if c.CA != nil {
				r.CA = *c.CA
			}
			if c.LocalPort != nil {
				r.Port = *c.LocalPort
			}
			if ip, err := netip.ParseAddr(c.Host); err == nil {
				r.Server = netip.AddrPortFrom(ip, port)
			} else {
				if strings.Trim(c.Host, "0123456789.") == "" {
					return out, invalidYAML
				}
				if v.HTTP != nil {
					r.Excluded = v.HTTP.Listen
				}
				r.Host = c.Host
				r.UpstreamPort = port
			}
			p.Resources[name] = r
		}
		// Do not assign an automatic data port over another listener or a
		// configured loopback upstream. Explicit conflicts still fail validation.
		p.reserved = map[uint16]bool{}
		reserve := func(a netip.AddrPort) {
			if a.Addr() == s.Listen.Addr() {
				p.reserved[a.Port()] = true
			}
		}
		if v.HTTP != nil {
			reserve(v.HTTP.Listen)
		}
		if v.Cloud != nil {
			reserve(v.Cloud.Listen)
		}
		if v.GitHub != nil {
			reserve(v.GitHub.Listen)
		}
		if v.Kube != nil {
			reserve(v.Kube.Listen)
			reserve(v.Kube.Settings.Server)
		}
		if v.MCP != nil {
			reserve(v.MCP.Listen)
			for _, backend := range v.MCP.Settings.Servers {
				reserve(backend.Address)
			}
		}
		for _, r := range p.Resources {
			reserve(r.Server)
		}
		out.Postgres = &section[Postgres]{Listen: s.Listen, Peer: s.Peer, Settings: p}
	}
	if err != nil && (len(d.Generated) != 0 || v.Kube != nil && v.Kube.Settings.GenerateClient) {
		return out, err
	}
	return out, nil
}

// yaml.v3 can coerce numbers and booleans into strings, parse octal ports,
// and accept YAML 1.1 boolean spellings. Keep v1/v2 decoding unchanged.
func v3Types(n *yaml.Node, key string, depth int) bool {
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.ShortTag() != "!!str" || !v3Types(n.Content[i+1], k.Value, depth+1) {
				return false
			}
		}
		return true
	case yaml.SequenceNode:
		for _, child := range n.Content {
			if !v3Types(child, key, depth+1) {
				return false
			}
		}
		return true
	case yaml.ScalarNode:
		switch {
		case depth == 1 && key == "version", depth == 2 && (key == "app_id" || key == "installation_id"), depth == 3 && key == "ports", depth == 4 && (key == "port" || key == "local_port"):
			value, err := strconv.ParseUint(n.Value, 10, 64)
			return n.ShortTag() == "!!int" && err == nil && strconv.FormatUint(value, 10) == n.Value
		case depth == 4 && key == "always":
			return n.ShortTag() == "!!bool" && (n.Value == "true" || n.Value == "false")
		default:
			return n.ShortTag() == "!!str"
		}
	}
	return false
}
