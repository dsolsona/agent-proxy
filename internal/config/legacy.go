package config

import (
	"net/netip"
	"time"
)

// Decode the v1 wire types before converting paths. In particular, v1
// accepts an empty unused alternative but never a v2 secret mapping.
type legacyConfig struct {
	Version int
	Worker  string
	Listen  netip.AddrPort
	Peer    netip.Addr
	HTTP    *Policy
	Cloud   *struct{ Cert, Key, Token, Refresh, Password string }
	Kube    *struct {
		Context, CA, Token, Cert, Key, Client string
		Server                                netip.AddrPort
	}
	Postgres *struct {
		Control, Password string
		First, Last       uint16
		Idle              time.Duration
		Resources         map[string]struct {
			Server                          netip.AddrPort
			CA, Role, Database, Secret, Env string
			Port                            uint16
			Always                          bool
		}
	}
	MCP *struct {
		Token   string
		Servers map[string]Server
	}
	GitHub *struct {
		Cert, Key      string
		ClientToken    string       `yaml:"client_token"`
		AppID          int64        `yaml:"app_id"`
		InstallationID int64        `yaml:"installation_id"`
		PrivateKey     SecretSource `yaml:"private_key"`
		Repositories   []string
		Permissions    map[string]string
	}
}

func (v legacyConfig) mode() (Config, error) {
	c := Config{Version: v.Version, Worker: v.Worker, Listen: v.Listen, Peer: v.Peer}
	file := func(path string) SecretSource { return SecretSource{File: path} }
	count := 0
	if v.HTTP != nil {
		count++
		c.HTTP = *v.HTTP
	}
	if g := v.Cloud; g != nil {
		count++
		c.Cloud = &Cloud{Cert: g.Cert, Key: file(g.Key), Password: file(g.Password), Token: file(g.Token), Refresh: g.Refresh}
	}
	if k := v.Kube; k != nil {
		count++
		c.Kube = &Kube{Context: k.Context, CA: k.CA, Token: file(k.Token), Cert: k.Cert, Key: file(k.Key), Client: k.Client, Server: k.Server}
	}
	if p := v.Postgres; p != nil {
		count++
		c.Postgres = &Postgres{Control: file(p.Control), Password: file(p.Password), First: p.First, Last: p.Last, Idle: p.Idle, Resources: make(map[string]Resource, len(p.Resources))}
		for name, r := range p.Resources {
			c.Postgres.Resources[name] = Resource{Server: r.Server, CA: r.CA, Role: r.Role, Database: r.Database,
				Secret: SecretSource{File: r.Secret, Env: r.Env}, LegacyFile: r.Secret != "", Port: r.Port, Always: r.Always}
		}
	}
	if m := v.MCP; m != nil {
		count++
		c.MCP = &MCP{Token: file(m.Token), Servers: m.Servers}
	}
	if g := v.GitHub; g != nil {
		count++
		c.GitHub = &GitHub{Cert: g.Cert, Key: file(g.Key), ClientToken: file(g.ClientToken), AppID: g.AppID,
			InstallationID: g.InstallationID, PrivateKey: g.PrivateKey, Repositories: g.Repositories, Permissions: g.Permissions}
	}
	if count != 1 {
		return Config{}, invalidYAML
	}
	return c, nil
}
