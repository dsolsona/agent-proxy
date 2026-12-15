// Package mcp aggregates a stateless JSON subset of MCP Streamable HTTP.
package mcp

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"agent-proxy/internal/config"
)

type object map[string]any
type definition map[string]jsontext.Value

const version = "2025-06-18"

var unavailable = errors.New("MCP server unavailable")
var client = http.Client{Transport: &http.Transport{IdleConnTimeout: time.Minute}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Rebuild each request. Never relay client headers, RPC envelopes or server errors.
func rpc(ctx context.Context, s config.Server, method string, params any) (jsontext.Value, error) {
	msg := object{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}
	if method == "notifications/initialized" {
		delete(msg, "id")
	}
	body, err := json.Marshal(msg)
	if err != nil {
		return nil, unavailable
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "http://"+s.Address.String()+"/mcp", bytes.NewReader(body))
	if err != nil {
		return nil, unavailable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", version)
	resp, err := client.Do(req)
	if err != nil {
		return nil, unavailable
	}
	defer resp.Body.Close()
	if resp.Header.Get("Mcp-Session-Id") != "" {
		return nil, unavailable
	}
	if method == "notifications/initialized" && resp.StatusCode == 202 {
		return nil, nil
	}
	if resp.StatusCode != 200 {
		return nil, unavailable
	}
	var reply struct {
		JSONRPC string         `json:"jsonrpc"`
		ID      int            `json:"id"`
		Result  jsontext.Value `json:"result"`
		Error   jsontext.Value `json:"error"`
	}
	if json.UnmarshalRead(io.LimitReader(resp.Body, 1<<20), &reply) != nil || reply.JSONRPC != "2.0" || reply.ID != 1 || reply.Result.Kind() != '{' || reply.Error != nil {
		return nil, unavailable
	}
	return reply.Result, nil
}

func catalog(ctx context.Context, name string, s config.Server) (map[string]definition, error) {
	init, err := rpc(ctx, s, "initialize", object{"protocolVersion": version, "capabilities": object{}, "clientInfo": object{"name": "agent-proxy", "version": "1"}})
	var hello struct {
		Version string `json:"protocolVersion"`
	}
	if err != nil || json.Unmarshal(init, &hello) != nil || hello.Version != version {
		return nil, unavailable
	}
	if _, err = rpc(ctx, s, "notifications/initialized", object{}); err != nil {
		return nil, err
	}
	tools := map[string]definition{}
	params := object{}
	seen := map[string]bool{}
	for range 32 {
		data, err := rpc(ctx, s, "tools/list", params)
		var page struct {
			Tools []definition `json:"tools"`
			Next  string       `json:"nextCursor"`
		}
		if err != nil || json.Unmarshal(data, &page) != nil || page.Tools == nil {
			return nil, unavailable
		}
		for _, tool := range page.Tools {
			var local string
			if json.Unmarshal(tool["name"], &local) != nil {
				return nil, unavailable
			}
			if !slices.Contains(s.Tools, local) {
				continue
			}
			full := name + "__" + local
			if tools[full] != nil {
				return nil, unavailable
			}
			tool["name"], _ = json.Marshal(full)
			tools[full] = tool
		}
		if page.Next == "" {
			return tools, nil
		}
		if seen[page.Next] {
			return nil, unavailable
		}
		seen[page.Next] = true
		params["cursor"] = page.Next
	}
	return nil, unavailable
}
