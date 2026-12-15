package config

import (
	"errors"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"time"
)

type Postgres struct {
	reserved          map[uint16]bool
	Control, Password SecretSource
	First, Last       uint16
	Idle              time.Duration
	Resources         map[string]Resource
}
type Resource struct {
	Server             netip.AddrPort
	Excluded           netip.AddrPort `yaml:"-"`
	Host               string         `yaml:"-"`
	UpstreamPort       uint16         `yaml:"-"`
	SystemRoots        bool           `yaml:"-"`
	CA, Role, Database string
	Secret             SecretSource
	LegacyFile         bool `yaml:"-"`
	Port               uint16
	Always             bool
}

func (p *Postgres) validate(listen netip.AddrPort) error {
	if !p.Control.Valid() || !p.Password.Valid() || strings.HasPrefix(p.Control.Env, "PG") || strings.HasPrefix(p.Password.Env, "PG") || len(p.Resources) == 0 || p.Idle < 0 || p.First > p.Last || p.First == 0 && p.Last != 0 {
		return errors.New("invalid postgres policy")
	}
	if p.Idle == 0 {
		p.Idle = 15 * time.Minute
	}
	used := map[uint16]bool{listen.Port(): true}
	maps.Copy(used, p.reserved)
	for name, r := range p.Resources {
		if !Name(name) || r.Host == "" && !Endpoint(r.Server) || r.Server == listen || !Name(r.Role) || !Name(r.Database) || !r.SystemRoots && !validPath(r.CA) || !r.Secret.Valid() || r.Port == 0 && p.First == 0 || used[r.Port] {
			return errors.New("invalid postgres resource")
		}
		if strings.HasPrefix(r.Secret.Env, "PG") {
			return errors.New("invalid postgres secret variable or reserved PG prefix")
		}
		if r.Port != 0 {
			used[r.Port] = true
		}
	}
	// Allocate once in name order. A port must never change owners with listener lifetime.
	next := int(p.First)
	for _, name := range slices.Sorted(maps.Keys(p.Resources)) {
		r := p.Resources[name]
		if r.Port != 0 {
			continue
		}
		for next <= int(p.Last) && used[uint16(next)] {
			next++
		}
		if next > int(p.Last) {
			return errors.New("insufficient reserved postgres ports")
		}
		r.Port = uint16(next)
		p.Resources[name] = r
		next++
	}
	return nil
}
