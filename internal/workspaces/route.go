package workspaces

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"selfide/internal/gui"
	"selfide/internal/store"
)

// SelfServer is the IDE's own MCP server (request_integration for on-demand escalation).
const SelfServer = "selfide"

// RequestTool is the full tool name the agent calls to ask for an integration.
const RequestTool = "mcp__" + SelfServer + "__request_integration"

var pathTok = regexp.MustCompile(`[\w./~-]+\.\w{1,8}`)

// Route returns ids of on-demand integrations whose triggers match the message (local, no model).
// "@id" in the text always selects that integration.
func Route(w Workspace, text string, files []string) []string {
	low := strings.ToLower(text)
	names := slices.Clone(files)
	names = append(names, pathTok.FindAllString(text, -1)...)
	var out []string
	for _, in := range w.Integrations {
		if in.Policy != "onDemand" {
			continue
		}
		if matches(in, low, names) {
			out = append(out, in.ID)
		}
	}
	return out
}

func matches(in Integration, low string, names []string) bool {
	if strings.Contains(low, "@"+in.ID) {
		return true
	}
	for _, k := range in.Triggers.Keywords {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if strings.HasPrefix(k, "/") && strings.HasSuffix(k, "/") && len(k) > 2 {
			// \w in Go is ASCII-only; triggers are often Cyrillic.
			src := strings.ReplaceAll(k[1:len(k)-1], `\w`, `[\p{L}\p{N}_]`)
			if re, err := regexp.Compile("(?i)" + src); err == nil && re.MatchString(low) {
				return true
			}
			continue
		}
		if strings.Contains(low, strings.ToLower(k)) {
			return true
		}
	}
	for _, u := range in.Triggers.URLs {
		if u = strings.ToLower(strings.TrimSpace(u)); u != "" && strings.Contains(low, u) {
			return true
		}
	}
	for _, g := range in.Triggers.Files {
		for _, n := range names {
			if ok, _ := filepath.Match(strings.ToLower(g), strings.ToLower(filepath.Base(n))); ok {
				return true
			}
		}
	}
	return false
}

// Code navigation tools of the IDE's own server (tier 0: no LLM, see internal/codeindex).
var CodeTools = []string{"mcp__" + SelfServer + "__find_symbol", "mcp__" + SelfServer + "__outline", "mcp__" + SelfServer + "__batch", "mcp__" + SelfServer + "__prepare"}

// SmartBashTool runs a command and returns compressed output (internal/smartbash).
const SmartBashTool = "mcp__" + SelfServer + "__smart_bash"

// SelfOptions: what the IDE's own server serves besides request_integration.
type SelfOptions struct {
	// CodeRoot: project root for find_symbol / outline ("" = off).
	CodeRoot string
	// SmartBashRoot: working dir of smart_bash ("" = off).
	SmartBashRoot string
	// AllowSmartBash: pre-approve smart_bash (the mode already runs Bash without asking).
	AllowSmartBash bool
	// AllowGUI: connect the GUI tools (internal/gui + the bundled DeskDive connector) and pre-approve them.
	AllowGUI bool
	// GUIDelegateModel: a Claude model (e.g. haiku) that runs the GUI tools for the lead. The lead gets
	// one gui_run tool instead of the GUI servers: every screen step then costs the light model, not the lead's.
	GUIDelegateModel string
	// GUIRoot: working dir of the delegated GUI worker.
	GUIRoot string
	// GUIBackground: the GUI tools work in a headless browser (nothing on screen) instead of DeskDive.
	GUIBackground bool
	// Ollama for smart_bash summaries ("" URL = default; Prefer false = rules only).
	OllamaURL, OllamaModel string
	PreferOllama           bool
	// Apple: Apple Intelligence as a local rung after Ollama. There are no cloud rungs.
	Apple bool
	// AskLocal: the ask_local tool (Apple model). OpenCodeRoot/OpenCodeModel: the opencode_run tool.
	AskLocal                                        bool
	OpenCodeRoot, OpenCodeModel, OpenCodeLightModel string
	// OpenCodeReadOnly: the mid model gets opencode_review only (no opencode_run).
	OpenCodeReadOnly bool
	// ClaudeRoot/ClaudeAskModel/ClaudeRunModel: claude_ask / claude_run for OpenCode-led turns
	// (Claude model ids only, never "opencode:…").
	ClaudeRoot, ClaudeAskModel, ClaudeRunModel string
}

// MCPConfig builds the inline --mcp-config JSON for the given integrations (+ the IDE's own
// server when catalog is non-empty or it serves tools of so). allowed: tool patterns to pre-approve.
func MCPConfig(w Workspace, ids []string, catalog []Integration, selfBin string, so SelfOptions) (string, []string) {
	servers, allowed := integrationServers(w, ids, selfBin)
	ocOn := so.OpenCodeRoot != "" && (so.OpenCodeModel != "" || so.OpenCodeLightModel != "")
	clOn := so.ClaudeRoot != "" && (so.ClaudeAskModel != "" || so.ClaudeRunModel != "")
	if (len(catalog) > 0 || so.CodeRoot != "" || so.SmartBashRoot != "" || so.AskLocal || ocOn || clOn || (so.AllowGUI && so.GUIDelegateModel != "")) && selfBin != "" {
		type item struct {
			ID      string `json:"id"`
			Summary string `json:"summary"`
		}
		var items []item
		for _, c := range catalog {
			items = append(items, item{c.ID, c.Summary})
		}
		b, _ := json.Marshal(items)
		env := map[string]string{"SELF_IDE_INTEGRATIONS": string(b)}
		// Delegated workers of this server get the turn's connectors too (the same IDE processes).
		if wc, wt := WorkerMCP(w, ids, selfBin); wc != "" {
			env[envWorkerMCP], env[envWorkerTools] = wc, strings.Join(wt, ",")
		}
		if len(catalog) > 0 {
			allowed = append(allowed, RequestTool)
		}
		if so.CodeRoot != "" {
			env["SELF_IDE_CODE_ROOT"] = so.CodeRoot
			allowed = append(allowed, CodeTools...)
		}
		if so.CodeRoot != "" || so.SmartBashRoot != "" {
			if so.PreferOllama {
				env["SELF_IDE_OLLAMA_URL"], env["SELF_IDE_OLLAMA_MODEL"] = so.OllamaURL, so.OllamaModel
			}
			if so.Apple {
				env["SELF_IDE_APPLE"] = "1"
			}
		}
		if so.AskLocal {
			env["SELF_IDE_ASK_LOCAL"] = "1"
			allowed = append(allowed, AskLocalTool)
		}
		if ocOn {
			env["SELF_IDE_OPENCODE_ROOT"], env["SELF_IDE_OPENCODE_MODEL"] = so.OpenCodeRoot, so.OpenCodeModel
			env["SELF_IDE_OPENCODE_LIGHT_MODEL"] = so.OpenCodeLightModel
			if so.OpenCodeModel != "" {
				allowed = append(allowed, OpenCodeReviewTool)
				if so.OpenCodeReadOnly {
					env["SELF_IDE_OPENCODE_READONLY"] = "1"
				} else {
					allowed = append(allowed, OpenCodeRunTool)
				}
			}
			if so.OpenCodeLightModel != "" {
				allowed = append(allowed, OpenCodeAskTool)
			}
		}
		if clOn {
			env["SELF_IDE_CLAUDE_ROOT"] = so.ClaudeRoot
			env["SELF_IDE_CLAUDE_ASK_MODEL"], env["SELF_IDE_CLAUDE_RUN_MODEL"] = so.ClaudeAskModel, so.ClaudeRunModel
			if so.ClaudeAskModel != "" {
				allowed = append(allowed, ClaudeAskTool)
			}
			if so.ClaudeRunModel != "" {
				allowed = append(allowed, ClaudeRunTool)
			}
		}
		if so.SmartBashRoot != "" {
			env["SELF_IDE_SMART_BASH_ROOT"] = so.SmartBashRoot
			if so.AllowSmartBash {
				allowed = append(allowed, SmartBashTool)
			}
		}
		if so.AllowGUI && so.GUIDelegateModel != "" {
			gs := map[string]any{gui.ServerName: map[string]any{"command": selfBin, "args": []string{"--mcp-gui"}}}
			gt := append([]string{}, gui.ToolNames...)
			if so.GUIBackground {
				gs[BrowserServer] = browserEntry(selfBin)
				gt = append(gt, "mcp__"+BrowserServer)
			} else if e, ok := deskDiveEntry(selfBin); ok {
				gs[DeskDiveServer] = e
				gt = append(gt, "mcp__"+DeskDiveServer)
			}
			gb, _ := json.Marshal(map[string]any{"mcpServers": gs})
			env["SELF_IDE_GUI_MCP"], env["SELF_IDE_GUI_TOOLS"] = string(gb), strings.Join(gt, ",")
			env["SELF_IDE_GUI_RUN_MODEL"], env["SELF_IDE_GUI_ROOT"] = so.GUIDelegateModel, so.GUIRoot
			allowed = append(allowed, GUIRunTool)
		}
		servers[SelfServer] = map[string]any{"command": selfBin, "args": []string{"--mcp-selfide"}, "env": env}
	}
	if so.AllowGUI && selfBin != "" && so.GUIDelegateModel == "" {
		// IDE-specific GUI tools (sandboxed IDE copy, open URL) + DeskDive for the screen itself.
		servers[gui.ServerName] = map[string]any{"command": selfBin, "args": []string{"--mcp-gui"}}
		allowed = append(allowed, gui.ToolNames...)
		if so.GUIBackground {
			servers[BrowserServer] = browserEntry(selfBin)
			allowed = append(allowed, "mcp__"+BrowserServer)
		} else if e, ok := deskDiveEntry(selfBin); ok {
			servers[DeskDiveServer] = e
			allowed = append(allowed, "mcp__"+DeskDiveServer)
		}
	}
	if len(servers) == 0 {
		return "", nil
	}
	b, _ := json.Marshal(map[string]any{"mcpServers": servers})
	return string(b), allowed
}

// CatalogPrompt: compact list of integrations the agent may request this turn.
func CatalogPrompt(catalog []Integration) string {
	if len(catalog) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Integrations available on request (not loaded now). If the task needs one, call request_integration with its id, then end your reply with one short sentence; the task continues automatically with it connected:\n")
	for _, c := range catalog {
		s := c.Summary
		if s == "" {
			s = c.Label
		}
		b.WriteString("- " + c.ID + ": " + s + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// SkillsPlugin builds a plugin dir exposing the workspace's skills (for --plugin-dir).
// "" when the workspace has none.
func SkillsPlugin(w Workspace) string {
	var skills []string
	for _, d := range w.SkillDirs {
		d = expand(d)
		if _, err := os.Stat(filepath.Join(d, "SKILL.md")); err == nil {
			skills = append(skills, d)
			continue
		}
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			p := filepath.Join(d, e.Name())
			if _, err := os.Stat(filepath.Join(p, "SKILL.md")); err == nil {
				skills = append(skills, p)
			}
		}
	}
	if len(skills) == 0 {
		return ""
	}
	root := filepath.Join(Dir(w.ID), "plugin")
	_ = os.RemoveAll(filepath.Join(root, "skills"))
	if err := os.MkdirAll(filepath.Join(root, "skills"), 0o755); err != nil {
		return ""
	}
	name := "ws-" + slug(w.Name)
	if name == "ws-" {
		name = "ws-" + w.ID
	}
	b, _ := json.Marshal(map[string]string{"name": name, "description": "Skills of workspace " + w.Name})
	if store.WriteAtomic(filepath.Join(root, ".claude-plugin", "plugin.json"), b) != nil {
		return ""
	}
	seen := map[string]bool{}
	for _, s := range skills {
		n := filepath.Base(s)
		if seen[n] {
			continue
		}
		seen[n] = true
		_ = os.Symlink(s, filepath.Join(root, "skills", n))
	}
	return root
}

// SkillNames lists the skills found in the workspace's skill folders.
func SkillNames(w Workspace) []string {
	var out []string
	for _, d := range w.SkillDirs {
		d = expand(d)
		if _, err := os.Stat(filepath.Join(d, "SKILL.md")); err == nil {
			out = append(out, filepath.Base(d))
			continue
		}
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			if _, err := os.Stat(filepath.Join(d, e.Name(), "SKILL.md")); err == nil {
				out = append(out, e.Name())
			}
		}
	}
	return out
}

// WithClaudeServers adds MCP servers from the user's Claude config as on-demand integrations
// (unless the workspace already defines one with that id, including as "off"). Agents run with
// --strict-mcp-config, so without this a server shown as connected in /mcp is invisible to them:
// now the router connects it when the message names it, and the agent can request it itself
// (request_integration) when it decides the task needs it.
func WithClaudeServers(w Workspace, servers map[string]map[string]any) Workspace {
	if len(servers) == 0 {
		return w
	}
	ids := make([]string, 0, len(servers))
	for id := range servers {
		if id != SelfServer && w.Integration(id) == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return w
	}
	slices.Sort(ids)
	w.Integrations = slices.Clone(w.Integrations)
	for _, id := range ids {
		kw := []string{id}
		for _, part := range strings.FieldsFunc(strings.ToLower(id), func(r rune) bool { return r == '-' || r == '_' || r == '.' || r == ' ' }) {
			if len(part) >= 4 && part != "server" && part != "cloud" && part != "local" && !slices.Contains(kw, part) {
				kw = append(kw, part)
			}
		}
		w.Integrations = append(w.Integrations, Integration{
			ID: id, Label: id, Server: servers[id], Policy: "always",
			Summary:  "MCP server \"" + id + "\" from your Claude config",
			Triggers: Triggers{Keywords: kw},
		})
	}
	return w
}
