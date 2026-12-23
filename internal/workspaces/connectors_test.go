package workspaces

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestStdioConnectorGoesThroughIDEHost(t *testing.T) {
	old := ProxySock
	ProxySock = "/tmp/x.sock"
	defer func() { ProxySock = old }()
	w := Workspace{ID: "w", Integrations: []Integration{
		{ID: "gw", Server: map[string]any{"command": "uvx", "args": []any{"workspace-mcp"}}, Policy: "always"},
		{ID: "remote", Server: map[string]any{"type": "http", "url": "https://x"}, Policy: "always"},
	}}
	cfg, allowed := MCPConfig(w, []string{"gw", "remote"}, nil, "/bin/selfide", SelfOptions{ClaudeRoot: "/p", ClaudeAskModel: "haiku"})
	var c struct {
		Servers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(cfg), &c); err != nil {
		t.Fatal(err)
	}
	gw := c.Servers["gw"]
	if gw["command"] != "/bin/selfide" || !strings.Contains(toJSON(gw["args"]), "--mcp-proxy") {
		t.Fatalf("stdio connector is not proxied: %v", gw)
	}
	if !strings.Contains(toJSON(gw["env"]), "workspace-mcp") {
		t.Fatalf("proxy lacks the spec: %v", gw)
	}
	if c.Servers["remote"]["url"] != "https://x" {
		t.Fatalf("remote changed: %v", c.Servers["remote"])
	}
	if !strings.Contains(strings.Join(allowed, ","), "mcp__gw") {
		t.Fatalf("allowed: %v", allowed)
	}
	// Delegated workers of the selfide server get the same connectors.
	self := toJSON(c.Servers[SelfServer]["env"])
	if !strings.Contains(self, envWorkerMCP) || !strings.Contains(self, "mcp__gw") {
		t.Fatalf("workers get no connectors: %s", self)
	}
}

func TestWorkerMCPFromContext(t *testing.T) {
	w := Workspace{ID: "w", Integrations: []Integration{{ID: "gw", Server: map[string]any{"command": "x"}}}}
	cfg, tools := WorkerMCP(w, []string{"gw"}, "")
	got, gt := workerMCP(WithWorkerMCP(context.Background(), cfg, tools))
	if got != cfg || len(gt) != 1 || gt[0] != "mcp__gw" {
		t.Fatalf("%q %v", got, gt)
	}
	if m := ocMCP(cfg); m["gw"] == nil {
		t.Fatalf("opencode mcp: %v", m)
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
