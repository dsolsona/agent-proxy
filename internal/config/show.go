package config

import (
	"io"

	"go.yaml.in/yaml/v3"
)

// Show uses an allowlist so new secret fields are private by default.
func Show(w io.Writer, modes []Config) error {
	out := map[string]any{"version": modes[0].Version, "worker": modes[0].Worker}
	for _, c := range modes {
		m := map[string]any{"listen": c.Listen.String(), "peer": c.Peer.String(), "credentials": "[redacted]"}
		switch {
		case c.Cloud != nil:
			out["cloud"] = m
		case c.Kube != nil:
			m["context"], m["server"] = c.Kube.Context, c.Kube.Server.String()
			out["kube"] = m
		case c.GitHub != nil:
			m["repositories"], m["permissions"] = c.GitHub.Repositories, c.GitHub.Permissions
			switch {
			case c.GitHub.Auth == nil:
				m["app_id"], m["installation_id"] = c.GitHub.AppID, c.GitHub.InstallationID
			case c.GitHub.Auth.GH:
				m["auth"] = "gh"
			default:
				m["auth"] = "token"
			}
			out["github"] = m
		case c.MCP != nil:
			m["servers"] = c.MCP.Servers
			out["mcp"] = m
		case c.Postgres != nil:
			dbs := map[string]any{}
			for name, r := range c.Postgres.Resources {
				host, port := r.Host, r.UpstreamPort
				if host == "" {
					host, port = r.Server.Addr().String(), r.Server.Port()
				}
				dbs[name] = map[string]any{"host": host, "port": port, "database": r.Database, "user": r.Role, "local_port": r.Port, "always": r.Always, "tls": "verify-full", "system_roots": r.SystemRoots}
			}
			m["connections"], m["idle"] = dbs, c.Postgres.Idle.String()
			out["postgres"] = m
		default:
			delete(m, "credentials")
			m["policy"] = c.HTTP
			out["http"] = m
		}
	}
	return yaml.NewEncoder(w).Encode(out)
}
