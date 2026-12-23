package gui

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

// ServerName is the MCP server name; tools are exposed as mcp__selfide-gui__<tool>.
const ServerName = "selfide-gui"

// ToolNames holds every full tool name this server exposes.
var ToolNames = []string{
	"mcp__selfide-gui__gui_open_url",
	"mcp__selfide-gui__gui_launch_ide",
	"mcp__selfide-gui__gui_close_ide",
}

// toolNames are the bare tool names accepted in tools/call (the mcp__ prefix is stripped too).
var toolNames = []string{"gui_open_url", "gui_launch_ide", "gui_close_ide"}

// toolDefs is the tools/list payload.
func toolDefs() []any {
	return []any{
		map[string]any{
			"name":        "gui_open_url",
			"description": "Open an http, https or file URL in the default browser or in a named one.",
			"inputSchema": map[string]any{"type": "object", "required": []string{"url"}, "properties": map[string]any{
				"url":     map[string]any{"type": "string"},
				"browser": map[string]any{"type": "string", "description": "Application name, e.g. Safari or Google Chrome"},
			}},
		},
		map[string]any{
			"name":        "gui_launch_ide",
			"description": "Launch a sandboxed copy of this IDE: a temp HOME with a private ~/.self_ide (configuration only, no secrets), SELF_IDE_SANDBOX=1. Returns its pid and sandbox dir for gui_close_ide.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
				"profile": map[string]any{"type": "string", "description": "Optional label recorded for this run"},
			}},
		},
		map[string]any{
			"name":        "gui_close_ide",
			"description": "Stop an IDE started with gui_launch_ide and delete its temp sandbox (only when it is under the system temp dir).",
			"inputSchema": map[string]any{"type": "object", "required": []string{"pid"}, "properties": map[string]any{
				"pid": map[string]any{"type": "number"},
			}},
		},
	}
}

// callArgs is the flat arguments object shared by every tool.
type callArgs struct {
	URL     string `json:"url"`
	Browser string `json:"browser"`
	Profile string `json:"profile"`
	Pid     int    `json:"pid"`
}

// toolError turns any failure into the text of a tool error result.
func toolError(err error) (string, bool) {
	if r := err; r != nil {
		return r.Error(), true
	}
	return "unknown error", true
}

// bareName drops the mcp__<server>__ prefix a client may keep on the tool name.
func bareName(n string) string {
	if i := strings.LastIndex(n, "__"); i >= 0 {
		n = n[i+2:]
	}
	return n
}

// callTool runs one tool and returns its text and whether it failed.
func callTool(name string, a callArgs, raw map[string]json.RawMessage) (out string, isErr bool) {
	defer func() {
		if r := recover(); r != nil {
			out, isErr = fmt.Sprintf("tool %s panicked: %v", name, r), true
		}
	}()
	switch bareName(name) {
	case "gui_open_url":
		if err := actionOpenURL(a.URL, a.Browser); err != nil {
			return toolError(err)
		}
		return "opened " + a.URL, false
	case "gui_launch_ide":
		msg, err := actionLaunchIDE(a.Profile)
		if err != nil {
			return toolError(err)
		}
		return msg, false
	case "gui_close_ide":
		if _, ok := raw["pid"]; !ok || a.Pid == 0 {
			return "pid is required", true
		}
		msg, err := actionCloseIDE(a.Pid)
		if err != nil {
			return toolError(err)
		}
		return msg, false
	}
	return "unknown tool " + name + ". Available: " + strings.Join(toolNames, ", "), true
}

// RunServer serves the GUI-control tools over stdio JSON-RPC (initialize, tools/list, tools/call),
// in the same framing as the IDE's own selfide server. It never panics; failures are tool errors.
func RunServer(in io.Reader, out io.Writer) (code int) {
	defer func() {
		if r := recover(); r != nil {
			code = 1
		}
	}()
	enc := json.NewEncoder(out)
	reply := func(id any, result any) { _ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}) }
	fail := func(id any, c int, msg string) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": c, "message": msg}})
	}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req struct {
			ID     any             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal([]byte(line), &req) != nil || req.ID == nil {
			continue // notifications (initialized) need no answer
		}
		switch req.Method {
		case "initialize":
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			_ = json.Unmarshal(req.Params, &p)
			if p.ProtocolVersion == "" {
				p.ProtocolVersion = "2024-11-05"
			}
			reply(req.ID, map[string]any{
				"protocolVersion": p.ProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": ServerName, "version": "1"},
			})
		case "ping":
			reply(req.ID, map[string]any{})
		case "tools/list":
			reply(req.ID, map[string]any{"tools": toolDefs()})
		case "tools/call":
			var p struct {
				Name      string                     `json:"name"`
				Arguments map[string]json.RawMessage `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			args, _ := json.Marshal(p.Arguments)
			var a callArgs
			_ = json.Unmarshal(args, &a)
			text, isErr := callTool(p.Name, a, p.Arguments)
			reply(req.ID, map[string]any{
				"content": []any{map[string]any{"type": "text", "text": text}},
				"isError": isErr,
			})
		default:
			fail(req.ID, -32601, "method not found")
		}
	}
	return 0
}

// Main is the `--mcp-gui` entry point; it exists for completeness and always returns an exit code.
func Main() int { return RunServer(os.Stdin, os.Stdout) }
