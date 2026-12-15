package config

import (
	"errors"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Postgres struct {
	Control, Password string
	First, Last       uint16
	Idle              time.Duration
	Resources         map[string]Resource
}
type Resource struct {
	Server                          netip.AddrPort
	CA, Role, Database, Secret, Env string
	Port                            uint16
	Always                          bool
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (p *Postgres) validate(listen netip.AddrPort) error {
	if p.Control == "" || p.Password == "" || p.Control == p.Password || len(p.Resources) == 0 || p.Idle < 0 || p.First > p.Last || p.First == 0 && p.Last != 0 {
		return errors.New("invalid postgres policy")
	}
	if p.Idle == 0 {
		p.Idle = 15 * time.Minute
	}
	used := map[uint16]bool{listen.Port(): true}
	for name, r := range p.Resources {
		if !Name(name) || !Endpoint(r.Server) || r.Server == listen || !Name(r.Role) || !Name(r.Database) || r.CA == "" || (r.Secret == "") == (r.Env == "") || r.Port == 0 && p.First == 0 || used[r.Port] {
			return errors.New("invalid postgres resource")
		}
		if r.Env != "" && (!envName.MatchString(r.Env) || strings.HasPrefix(r.Env, "PG")) {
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
