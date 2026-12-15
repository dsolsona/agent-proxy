package mcp

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"agent-proxy/internal/config"
)

func TestPaginationAndCalls(t *testing.T) {
	var calls atomic.Int32
	var loop, removed atomic.Bool
	var allowed []string
	for i := range 33 {
		allowed = append(allowed, fmt.Sprintf("tool%02d", i))
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("client token forwarded")
		}
		var msg struct {
			Method string `json:"method"`
			Params object `json:"params"`
		}
		if json.UnmarshalRead(r.Body, &msg) != nil {
			t.Error("invalid request")
			return
		}
		result := object{}
		switch msg.Method {
		case "initialize":
			result["protocolVersion"] = version
		case "notifications/initialized":
			w.WriteHeader(202)
			return
		case "tools/list":
			if msg.Params["cursor"] == nil || loop.Load() {
				result["tools"] = []object{{"name": "denied"}}
				result["nextCursor"] = "opaque"
			} else {
				if msg.Params["cursor"] != "opaque" {
					t.Error("unexpected cursor")
				}
				var tools []object
				for _, name := range allowed {
					if removed.Load() && name == "tool32" {
						continue
					}
					tools = append(tools, object{"name": name})
				}
				result["tools"] = tools
			}
		case "tools/call":
			calls.Add(1)
			if msg.Params["name"] != "tool32" {
				t.Error("unauthorized invocation")
			}
			result["content"] = []object{}
		default:
			t.Error("unexpected method")
		}
		json.MarshalWrite(w, object{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	defer s.Close()
	token := strings.Repeat("secret", 6)
	file := t.TempDir() + "/token"
	if err := os.WriteFile(file, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Listen: netip.MustParseAddrPort("127.0.0.1:3133"), MCP: &config.MCP{Token: config.SecretSource{File: file}, Servers: map[string]config.Server{"local": {Address: netip.MustParseAddrPort(s.Listener.Addr().String()), Tools: allowed}}}}
	var logs bytes.Buffer
	h, err := New(t.Context(), cfg, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, params, auth string, status int) string {
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":%q,"params":%s}`, method, params)))
		r.Host = cfg.Listen.String()
		r.Header.Set("Authorization", "Bearer "+auth)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("status %d", w.Code)
		}
		return w.Body.String()
	}
	send("tools/list", "{}", "wrong", 403)
	send("tools/call", `{"name":"local__tool32","name":"local__denied"}`, token, 400)
	first := send("tools/list", "{}", token, 200)
	if strings.Contains(first, "denied") || strings.Contains(first, "opaque") || strings.Count(first, "local__") != 32 || !strings.Contains(first, `"nextCursor":"32"`) {
		t.Fatal(first)
	}
	if !strings.Contains(send("tools/list", `{"cursor":"32"}`, token, 200), "local__tool32") {
		t.Fatal("missing page")
	}
	call := `{"name":"local__tool32","arguments":{"query":"payload"}}`
	if !strings.Contains(send("tools/call", call, token, 200), "content") {
		t.Fatal("call failed")
	}
	removed.Store(true)
	for method, params := range map[string]string{"tools/call": call, "tools/list": `{"cursor":"-1"}`, "resources/read": "{}"} {
		if !strings.Contains(send(method, params, token, 200), "error") {
			t.Fatal(method)
		}
	}
	loop.Store(true)
	if !strings.Contains(send("tools/list", "{}", token, 200), "error") || calls.Load() != 1 {
		t.Fatal("policy failed")
	}
	if strings.Contains(logs.String(), "payload") || strings.Contains(logs.String(), token) {
		t.Fatal("leak")
	}
}

// Two independently constructed handlers must not share a backend connection.
func TestTransportOwnership(t *testing.T) {
	peers := make(chan string, 2)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			Method string `json:"method"`
		}
		if json.UnmarshalRead(r.Body, &msg) != nil {
			t.Error("bad backend request")
			return
		}
		switch msg.Method {
		case "initialize":
			peers <- r.RemoteAddr
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`)
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/list":
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"tools":[]}}`)
		}
	}))
	defer s.Close()
	token := strings.Repeat("m", 32)
	t.Setenv("MCP_TEST", token)
	cfg := config.Config{Listen: netip.MustParseAddrPort("127.0.0.1:3133"), MCP: &config.MCP{Token: config.SecretSource{Env: "MCP_TEST"}, Servers: map[string]config.Server{"local": {Address: netip.MustParseAddrPort(s.Listener.Addr().String()), Tools: []string{"lookup"}}}}}
	for range 2 {
		h, err := New(t.Context(), cfg, slog.Default())
		if err != nil {
			t.Fatal(err)
		}
		defer h.(interface{ Close() }).Close()
		req := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Host = cfg.Listen.String()
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"tools"`) {
			t.Fatal("list failed")
		}
	}
	if <-peers == <-peers {
		t.Fatal("MCP gateways shared a backend connection")
	}
}
