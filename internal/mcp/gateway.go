package mcp

import (
	"context"
	"crypto/subtle"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"agent-proxy/internal/config"
	"agent-proxy/internal/secrets"
)

type request struct {
	Version string         `json:"jsonrpc"`
	ID      jsontext.Value `json:"id"`
	Method  string         `json:"method"`
	Params  jsontext.Value `json:"params"`
}

type gateway struct {
	client  http.Client
	listen  string
	servers map[string]config.Server
	token   string
	log     *slog.Logger
}

func (g *gateway) Close() { g.client.CloseIdleConnections() }

func New(ctx context.Context, c config.Config, log *slog.Logger) (http.Handler, error) {
	data, err := secrets.Resolve(ctx, c.MCP.Token)
	token := strings.TrimSpace(string(data))
	if err != nil || len(token) < 32 || !secrets.ValidBearer(token) {
		return nil, errors.New("require MCP client token of at least 32 bytes")
	}
	return &gateway{
		client: http.Client{Transport: &http.Transport{IdleConnTimeout: time.Minute}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		listen: c.Listen.String(), servers: c.MCP.Servers, token: token, log: log,
	}, nil
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != g.listen || r.RequestURI != "/mcp" || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+g.token)) != 1 {
		g.log.Warn("deny")
		w.WriteHeader(403)
		return
	}
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	var req request
	if json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 1<<20), &req, json.RejectUnknownMembers(true)) != nil || req.Version != "2.0" {
		w.WriteHeader(400)
		return
	}
	if req.Method == "notifications/initialized" && req.ID == nil {
		w.WriteHeader(202)
		return
	}
	if req.ID.Kind() != '"' && req.ID.Kind() != '0' {
		w.WriteHeader(400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	result, code := g.dispatch(ctx, req)
	reply := object{"jsonrpc": "2.0", "id": req.ID}
	if code != 0 {
		g.log.Warn("deny", "code", code)
		reply["error"] = object{"code": code, "message": "request rejected"}
	} else {
		g.log.Info("allow", "method", req.Method)
		reply["result"] = result
	}
	w.Header().Set("Content-Type", "application/json")
	json.MarshalWrite(w, reply)
}
func (g *gateway) dispatch(ctx context.Context, r request) (any, int) {
	servers := g.servers
	switch r.Method {
	case "initialize":
		return object{"protocolVersion": version, "capabilities": object{"tools": object{}}, "serverInfo": object{"name": "agent-proxy", "version": "1"}}, 0
	case "tools/list":
		var params struct {
			Cursor string `json:"cursor"`
		}
		if r.Params != nil && json.Unmarshal(r.Params, &params) != nil {
			return nil, -32602
		}
		offset := 0
		if params.Cursor != "" {
			n, err := strconv.Atoi(params.Cursor)
			if err != nil || n < 0 {
				return nil, -32602
			}
			offset = n
		}
		var all []definition
		for _, name := range slices.Sorted(maps.Keys(servers)) {
			tools, err := g.catalog(ctx, name, servers[name])
			if err != nil {
				return nil, -32603
			}
			for _, key := range slices.Sorted(maps.Keys(tools)) {
				all = append(all, tools[key])
			}
		}
		if offset > len(all) {
			return nil, -32602
		}
		end := min(offset+32, len(all))
		result := object{"tools": all[offset:end]}
		if end < len(all) {
			result["nextCursor"] = strconv.Itoa(end)
		}
		return result, 0
	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments jsontext.Value `json:"arguments"`
		}
		if json.Unmarshal(r.Params, &params) != nil {
			return nil, -32602
		}
		name, local, ok := strings.Cut(params.Name, "__")
		s, assigned := servers[name]
		if !ok || !assigned || !slices.Contains(s.Tools, local) {
			return nil, -32602
		}
		if params.Arguments == nil {
			params.Arguments = jsontext.Value("{}")
		}
		if params.Arguments.Kind() != '{' {
			return nil, -32602
		}
		tools, err := g.catalog(ctx, name, s)
		if err != nil {
			return nil, -32603
		}
		if tools[params.Name] == nil {
			return nil, -32602
		}
		result, err := g.rpc(ctx, s, "tools/call", object{"name": local, "arguments": params.Arguments})
		if err != nil {
			return nil, -32603
		}
		return result, 0
	default:
		return nil, -32601
	}
}
