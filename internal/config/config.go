// Package config validates the gateway configuration before opening a listener.
package config

import (
	"errors"
	"fmt"
	"io"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

type Config struct {
	Version  int
	Worker   string
	Listen   netip.AddrPort
	Peer     netip.Addr
	HTTP     Policy
	Cloud    *Cloud
	Kube     *Kube
	Postgres *Postgres
	MCP      *MCP
	GitHub   *GitHub
}

type Kube struct {
	Context, CA, Token, Cert, Key, Client string
	Server                                netip.AddrPort
}

type Cloud struct{ Cert, Key, Token, Refresh, Password string }

type Policy struct {
	Mode        string
	Ports       []uint16
	Allow, Deny []string
	Block       []netip.Prefix
}

func Read(r io.Reader) (Config, error) {
	var c Config
	d := yaml.NewDecoder(r)
	d.KnownFields(true)
	if err := d.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	if err := d.Decode(new(any)); !errors.Is(err, io.EOF) {
		return Config{}, errors.New("expected one YAML document")
	}
	if c.Version != 1 || c.Worker == "" {
		return Config{}, errors.New("version 1 and worker required")
	}
	local := c.Listen.Addr()
	for _, a := range []netip.Addr{local, c.Peer} {
		if !a.Is4() || !(a.IsLoopback() || a.IsPrivate()) {
			return Config{}, errors.New("listen and peer require explicit private or loopback IPv4 addresses")
		}
	}
	if c.Listen.Port() == 0 || local.IsLoopback() != c.Peer.IsLoopback() {
		return Config{}, errors.New("invalid listener port or incompatible peer")
	}
	p := c.HTTP
	if c.Cloud != nil || c.Kube != nil || c.Postgres != nil || c.MCP != nil || c.GitHub != nil {
		if c.Listen.Addr().String() != "127.0.0.1" || c.Peer != local || p.Mode != "" || p.Ports != nil || p.Allow != nil || p.Deny != nil || p.Block != nil {
			return Config{}, errors.New("dedicated loopback listener required")
		}
		if c.GitHub != nil {
			if c.Cloud != nil || c.Kube != nil || c.Postgres != nil || c.MCP != nil {
				return Config{}, errors.New("multiple listeners")
			}
			return c, c.GitHub.validate()
		}
		if c.MCP != nil {
			if c.Cloud != nil || c.Kube != nil || c.Postgres != nil {
				return Config{}, errors.New("multiple listeners")
			}
			return c, c.MCP.validate(c.Listen)
		}
		if db := c.Postgres; db != nil {
			if c.Cloud != nil || c.Kube != nil {
				return Config{}, errors.New("multiple listeners")
			}
			return c, db.validate(c.Listen)
		}
		if k := c.Kube; k != nil {
			if k.Cert == "" || k.Key == "" || k.Client == "" || k.Cert == k.Client || k.Cert == k.Key || k.Key == k.Client {
				return Config{}, errors.New("kube requires distinct gateway cert, key and client certificate")
			}
			if c.Cloud != nil || !Name(k.Context) || k.CA == "" || k.Token == "" || !Endpoint(k.Server) || k.Server == c.Listen {
				return Config{}, errors.New("invalid dedicated kube context")
			}
			return c, nil
		}
		if c.Cloud.Password == "" || c.Cloud.Password == c.Cloud.Token || c.Cloud.Password == c.Cloud.Key || c.Cloud.Cert == "" || c.Cloud.Key == "" || (c.Cloud.Token == "") == (c.Cloud.Refresh == "") || c.Cloud.Refresh != "" && !filepath.IsAbs(c.Cloud.Refresh) {
			return Config{}, errors.New("cloud requires cert, key, a separate client password and exactly one token file or absolute refresh program")
		}
		return c, nil
	}
	if len(p.Ports) == 0 || slices.Contains(p.Ports, 0) {
		return Config{}, errors.New("http.ports requires nonzero ports")
	}
	switch p.Mode {
	case "allowlist":
		if len(p.Allow) == 0 {
			return Config{}, errors.New("empty allowlist")
		}
	case "denylist":
		if len(p.Deny) == 0 && len(p.Block) == 0 || len(p.Allow) > 0 {
			return Config{}, errors.New("denylist requires deny or block and no allow")
		}
	case "allow_all":
		if len(p.Allow)+len(p.Deny) != 0 {
			return Config{}, errors.New("allow_all excludes domain rules")
		}
	default:
		return Config{}, errors.New("unknown http.mode")
	}
	for _, rules := range [][]string{p.Allow, p.Deny} {
		for _, rule := range rules {
			name, wild := strings.CutPrefix(rule, "*.")
			if !ValidHost(name) || rule != strings.ToLower(rule) {
				return Config{}, fmt.Errorf("invalid lowercase host rule %q", rule)
			}
			if _, err := netip.ParseAddr(name); wild && err == nil {
				return Config{}, errors.New("wildcard requires a DNS suffix")
			}
		}
	}
	for _, prefix := range p.Block {
		if !prefix.Addr().Is4() || prefix != prefix.Masked() {
			return Config{}, errors.New("block requires canonical IPv4 networks")
		}
	}
	return c, nil
}

func ValidHost(name string) bool {
	if ip, err := netip.ParseAddr(name); err == nil {
		return ip.Is4()
	}
	if len(name) > 253 || !strings.Contains(name, ".") {
		return false
	}
	for label := range strings.SplitSeq(name, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func matches(rules []string, name string) bool {
	for _, s := range rules {
		if suffix, wild := strings.CutPrefix(s, "*"); s == name || wild && strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

func (p Policy) Allows(name string, port uint16) bool {
	return ValidHost(name) && slices.Contains(p.Ports, port) && !matches(p.Deny, name) && (p.Mode != "allowlist" || matches(p.Allow, name))
}

// Exclude special-use IPv4 space even when the domain policy is permissive.
var special = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

func (p Policy) Public(ip netip.Addr) bool {
	if !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() || matches(p.Deny, ip.String()) {
		return false
	}
	for _, ranges := range [][]netip.Prefix{special, p.Block} {
		for _, prefix := range ranges {
			if prefix.Contains(ip) {
				return false
			}
		}
	}
	return true
}

func Name(s string) bool {
	if len(s) == 0 || len(s) > 63 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

func Endpoint(a netip.AddrPort) bool {
	ip := a.Addr()
	return a.Port() != 0 && ip.Is4() && (ip.IsPrivate() || ip.IsLoopback() || Policy{}.Public(ip))
}
