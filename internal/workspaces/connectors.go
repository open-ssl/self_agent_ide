package workspaces

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"selfide/internal/mcphost"
)

// ProxySock: the socket of the IDE's connector host (internal/mcphost). Set at startup; "" = the
// host is not running (tests, CLI modes) and stdio connectors are started by the agent CLI.
var ProxySock string

// Connector env names: the proxy's target, and the turn's connectors handed on to workers.
const (
	envProxySock   = "SELF_IDE_MCP_SOCK"
	envProxySpec   = "SELF_IDE_MCP_SPEC"
	envWorkerMCP   = "SELF_IDE_WORKER_MCP"
	envWorkerTools = "SELF_IDE_WORKER_TOOLS"
)

// Spec: the host's view of one integration.
func Spec(w Workspace, in Integration) mcphost.Spec {
	s := mcphost.Spec{Workspace: w.ID, ID: in.ID, Server: in.Server}
	if in.Probe != nil && in.Probe.Tool != "" {
		s.Probe = &mcphost.Probe{Tool: in.Probe.Tool, Args: in.Probe.Args}
	}
	return s
}

// Specs: every hostable integration of the workspaces (for mcphost.Host.Sync).
func Specs(list []Workspace) []mcphost.Spec {
	var out []mcphost.Spec
	for _, w := range list {
		for _, in := range w.Integrations {
			if in.Server != nil && mcphost.Hostable(in.Server) {
				out = append(out, Spec(w, in))
			}
		}
	}
	if s, ok := deskDiveSpec(); ok { // the built-in connectors must survive every Sync
		out = append(out, s)
	}
	out = append(out, browserSpec())
	return out
}

// serverEntry: the MCP config entry an agent CLI gets for the integration. A stdio connector
// becomes a proxy to the IDE's long-lived process; a remote one is passed as is.
func serverEntry(w Workspace, in Integration, selfBin string) map[string]any {
	if ProxySock == "" || selfBin == "" || !mcphost.Hostable(in.Server) {
		return in.Server
	}
	b, _ := json.Marshal(Spec(w, in))
	return map[string]any{"command": selfBin, "args": []string{"--mcp-proxy"},
		"env": map[string]string{envProxySock: ProxySock, envProxySpec: string(b)}}
}

// integrationServers: MCP servers and allowed tool names for the integrations ids.
func integrationServers(w Workspace, ids []string, selfBin string) (map[string]any, []string) {
	servers := map[string]any{}
	var allowed []string
	for _, id := range ids {
		in := w.Integration(id)
		if in == nil || in.Server == nil {
			continue
		}
		servers[id] = serverEntry(w, *in, selfBin)
		if len(in.Tools) > 0 {
			for _, t := range in.Tools {
				allowed = append(allowed, "mcp__"+id+"__"+t)
			}
		} else {
			allowed = append(allowed, "mcp__"+id)
		}
	}
	return servers, allowed
}

// WorkerMCP: the --mcp-config JSON and allowed tools that hand the turn's connectors on to
// delegated workers (claude_ask/run, opencode_*, orchestrated tasks). "" when there are none.
func WorkerMCP(w Workspace, ids []string, selfBin string) (cfg string, tools []string) {
	servers, tools := integrationServers(w, ids, selfBin)
	if len(servers) == 0 {
		return "", nil
	}
	b, _ := json.Marshal(map[string]any{"mcpServers": servers})
	return string(b), tools
}

type workerKey struct{}

type workerConnectors struct {
	cfg   string
	tools []string
}

// WithWorkerMCP: workers run with ctx get these connectors (see WorkerMCP).
func WithWorkerMCP(ctx context.Context, cfg string, tools []string) context.Context {
	if cfg == "" {
		return ctx
	}
	return context.WithValue(ctx, workerKey{}, workerConnectors{cfg, tools})
}

// WithoutWorkerMCP: workers run with ctx get no connectors (not even the env fallback). Every
// connector's tool list is part of a worker's start-up context, so a task that does not use one
// should not carry it.
func WithoutWorkerMCP(ctx context.Context) context.Context {
	return context.WithValue(ctx, workerKey{}, workerConnectors{})
}

// workerMCP: the connectors for a worker: from ctx, else from the selfide server's env.
func workerMCP(ctx context.Context) (string, []string) {
	if v, ok := ctx.Value(workerKey{}).(workerConnectors); ok {
		return v.cfg, v.tools
	}
	cfg := os.Getenv(envWorkerMCP)
	var tools []string
	for _, t := range strings.Split(os.Getenv(envWorkerTools), ",") {
		if t = strings.TrimSpace(t); t != "" {
			tools = append(tools, t)
		}
	}
	return cfg, tools
}

// ocMCP converts a {"mcpServers":…} config into opencode's "mcp" section.
func ocMCP(inline string) map[string]any {
	var cfg struct {
		Servers map[string]map[string]any `json:"mcpServers"`
	}
	if inline == "" || json.Unmarshal([]byte(inline), &cfg) != nil {
		return nil
	}
	out := map[string]any{}
	for name, s := range cfg.Servers {
		if url, _ := s["url"].(string); url != "" {
			e := map[string]any{"type": "remote", "url": url, "enabled": true}
			if h, ok := s["headers"].(map[string]any); ok {
				e["headers"] = h
			}
			out[name] = e
			continue
		}
		cmd, _ := s["command"].(string)
		if cmd == "" {
			continue
		}
		argv := []any{cmd}
		if a, ok := s["args"].([]any); ok {
			argv = append(argv, a...)
		}
		e := map[string]any{"type": "local", "command": argv, "enabled": true}
		if env, ok := s["env"].(map[string]any); ok {
			e["environment"] = env
		}
		out[name] = e
	}
	return out
}

// ConnectorRules: the system prompt rule for turns with connectors. The same for every connector
// (Google, Jira, anything added later) and every model.
func ConnectorRules(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	return "Connectors connected by Self IDE this turn: " + strings.Join(ids, ", ") + ". " +
		"They run as long-lived processes owned by the IDE and are shared by every model and agent. " +
		"Work with an external service (Google Drive/Docs/Sheets, Jira, …) ONLY through its connector's tools (mcp__<id>__*). " +
		"Never replace a connector with your own code: no hand-written scripts, raw HTTP/REST calls, curl, " +
		"your own OAuth flows or local callback servers, and never read, write or refresh its token files. " +
		"Read a connector error before acting on it. Only a real sign-in problem (\"ACTION REQUIRED\", HTTP 401, " +
		"invalid_grant, an expired or revoked token) or a missing connector means: stop and tell the user to open " +
		"Settings → Workspaces → Integrations and use Sign in / Check for that connector, then retry the same tool. " +
		"Any other API error is a problem with your call, not with sign-in, even when the message adds \"you might need to " +
		"re-authenticate\": HTTP 400 \"invalid argument\" (often a wrong ID, e.g. a folder ID passed as a spreadsheet ID), " +
		"403 fileNotDownloadable (export a Docs/Sheets file instead of downloading it), 404 (wrong ID or no access to " +
		"that file). Check the IDs and arguments with the connector's own list/search/info tools and retry; " +
		"ask the user only for a file you cannot find or cannot access."
}
