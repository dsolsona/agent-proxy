package config

import (
	"errors"
	"net/netip"
	"regexp"
)

type MCP struct {
	Token   SecretSource
	Servers map[string]Server
}

type Server struct {
	Address netip.AddrPort
	Tools   []string
}

var toolName = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

func (m *MCP) validate(local netip.AddrPort) error {
	if len(m.Servers) == 0 || len(m.Servers) > 16 || !m.Token.Valid() {
		return errors.New("MCP requires client token and 1-16 servers")
	}
	for name, s := range m.Servers {
		if !Name(name) || len(s.Tools) == 0 || s.Address.Addr() != local.Addr() || s.Address.Port() == 0 || s.Address == local {
			return errors.New("invalid local MCP server")
		}
		seen := map[string]bool{}
		for _, tool := range s.Tools {
			if seen[tool] || !toolName.MatchString(tool) || len(name)+2+len(tool) > 128 {
				return errors.New("invalid MCP tool assignment")
			}
			seen[tool] = true
		}
	}
	return nil
}
