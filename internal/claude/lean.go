package claude

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"selfide/internal/store"
)

// Lean launch: every `claude -p` from the IDE ignores the user's global MCP servers, skills and
// plugins (--strict-mcp-config, --disable-slash-commands, plugins switched off via --settings).
// What a turn needs is passed explicitly (--mcp-config, --tools).

// UserPlugins lists plugins enabled in <configDir>/settings.json ("" = ~/.claude), to switch
// them off per process.
func UserPlugins(configDir string) []string {
	if configDir == "" {
		configDir = filepath.Join(store.Home(), ".claude")
	}
	var s struct {
		EnabledPlugins map[string]bool `json:"enabledPlugins"`
	}
	if !store.ReadJSON(filepath.Join(configDir, "settings.json"), &s) {
		return nil
	}
	var out []string
	for k, on := range s.EnabledPlugins {
		if on {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// settingsJSON builds the single --settings value (the CLI keeps only the last --settings flag):
// plugins off plus, in Safe mode, the guard hook from safePath.
// imageHook: the Read hook that shrinks and deduplicates images (any mode).
func settingsJSON(disabledPlugins, enabledPlugins []string, safePath, editOnlyHook string, imageHook ...string) (string, error) {
	s := map[string]any{}
	if safePath != "" {
		b, err := os.ReadFile(safePath)
		if err != nil {
			return "", errors.New("Safe mode: hook settings file not readable: " + err.Error())
		}
		if err := json.Unmarshal(b, &s); err != nil {
			return "", errors.New("Safe mode: hook settings file is invalid: " + err.Error())
		}
	}
	if editOnlyHook != "" {
		hooks, _ := s["hooks"].(map[string]any)
		if hooks == nil {
			hooks = map[string]any{}
		}
		pre, _ := hooks["PreToolUse"].([]any)
		hooks["PreToolUse"] = append(pre, map[string]any{
			"matcher": "Edit|Write|MultiEdit|NotebookEdit",
			"hooks":   []any{map[string]any{"type": "command", "command": editOnlyHook, "timeout": 10}},
		})
		s["hooks"] = hooks
	}
	if len(imageHook) > 0 && imageHook[0] != "" {
		hooks, _ := s["hooks"].(map[string]any)
		if hooks == nil {
			hooks = map[string]any{}
		}
		pre, _ := hooks["PreToolUse"].([]any)
		hooks["PreToolUse"] = append(pre, map[string]any{
			"matcher": "Read|Grep|Glob",
			"hooks":   []any{map[string]any{"type": "command", "command": imageHook[0], "timeout": 20}},
		})
		s["hooks"] = hooks
	}
	if len(imageHook) > 1 && imageHook[1] != "" {
		// Mode guard: hooks are not part of the prompt, so limits can change without touching the cache.
		hooks, _ := s["hooks"].(map[string]any)
		if hooks == nil {
			hooks = map[string]any{}
		}
		pre, _ := hooks["PreToolUse"].([]any)
		hooks["PreToolUse"] = append(pre, map[string]any{
			"matcher": "*",
			"hooks":   []any{map[string]any{"type": "command", "command": imageHook[1], "timeout": 10}},
		})
		s["hooks"] = hooks
	}
	if len(disabledPlugins)+len(enabledPlugins) > 0 {
		ep := map[string]bool{}
		for _, p := range disabledPlugins {
			ep[p] = false
		}
		for _, p := range enabledPlugins {
			ep[p] = true
		}
		s["enabledPlugins"] = ep
	}
	if len(s) == 0 {
		return "", nil
	}
	b, _ := json.Marshal(s)
	return string(b), nil
}

// MCPServerConfigFile writes a one-server --mcp-config file for name, looked up in the project's
// .mcp.json, the project entry of ~/.claude.json, then the user's ~/.claude.json. "" if not found
// (claude.ai connectors cannot be passed this way).
func MCPServerConfigFile(name, cwd string) string {
	if name == "" {
		return ""
	}
	cfg := findMCPServer(name, cwd)
	if cfg == nil {
		return ""
	}
	b, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{name: cfg}})
	h := sha1.Sum(b)
	p := filepath.Join(store.AppDir(), "mcp", hex.EncodeToString(h[:])[:16]+".json")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	if store.WriteAtomic(p, b) != nil {
		return ""
	}
	return p
}

func findMCPServer(name, cwd string) any {
	type servers struct {
		MCPServers map[string]any `json:"mcpServers"`
	}
	var proj servers
	if store.ReadJSON(filepath.Join(cwd, ".mcp.json"), &proj) && proj.MCPServers[name] != nil {
		return proj.MCPServers[name]
	}
	var user struct {
		MCPServers map[string]any     `json:"mcpServers"`
		Projects   map[string]servers `json:"projects"`
	}
	if !store.ReadJSON(filepath.Join(store.Home(), ".claude.json"), &user) {
		return nil
	}
	if p, ok := user.Projects[cwd]; ok && p.MCPServers[name] != nil {
		return p.MCPServers[name]
	}
	return user.MCPServers[name]
}

var nonToolChar = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// MCPToolPrefix is the tool-name prefix the CLI gives a server ("claude.ai Google Drive" → mcp__claude_ai_Google_Drive).
func MCPToolPrefix(name string) string { return "mcp__" + nonToolChar.ReplaceAllString(name, "_") }

// ClaudeAIDeny: with claude.ai connectors enabled the CLI loads every configured server too, so
// block (by name) all servers from .mcp.json / ~/.claude.json except keep, and the known connectors
// that are not in allow. Names are the workspace's own integration ids (their tools stay allowed).
func ClaudeAIDeny(cwd string, keep, known, allow []string) []string {
	type servers struct {
		MCPServers map[string]any `json:"mcpServers"`
	}
	names := map[string]bool{}
	var proj servers
	if store.ReadJSON(filepath.Join(cwd, ".mcp.json"), &proj) {
		for k := range proj.MCPServers {
			names[k] = true
		}
	}
	var user struct {
		MCPServers map[string]any     `json:"mcpServers"`
		Projects   map[string]servers `json:"projects"`
	}
	if store.ReadJSON(filepath.Join(store.Home(), ".claude.json"), &user) {
		for k := range user.MCPServers {
			names[k] = true
		}
		for k := range user.Projects[cwd].MCPServers {
			names[k] = true
		}
	}
	for _, k := range keep {
		delete(names, k)
	}
	for _, k := range known {
		if !slices.Contains(allow, k) {
			names[k] = true
		}
	}
	var out []string
	for k := range names {
		out = append(out, MCPToolPrefix(k))
	}
	sort.Strings(out)
	return out
}

// InstalledPlugins lists plugin ids installed for the shared login (~/.claude/plugins).
func InstalledPlugins() []string {
	var f struct {
		Plugins map[string]any `json:"plugins"`
	}
	store.ReadJSON(filepath.Join(store.Home(), ".claude", "plugins", "installed_plugins.json"), &f)
	out := make([]string, 0, len(f.Plugins))
	for k := range f.Plugins {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// MCPSource is an MCP server already configured for Claude Code (to import into a workspace).
type MCPSource struct {
	Name   string `json:"name"`
	Source string `json:"source"` // project | local | user | file
	Server any    `json:"server"`
}

// MCPConfigs lists MCP servers from .mcp.json, ~/.claude.json (project + user) and ~/.claude/mcp.json.
func MCPConfigs(cwd string) []MCPSource {
	type servers struct {
		MCPServers map[string]any `json:"mcpServers"`
	}
	var out []MCPSource
	add := func(src string, m map[string]any) {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			out = append(out, MCPSource{k, src, m[k]})
		}
	}
	var proj servers
	if cwd != "" && store.ReadJSON(filepath.Join(cwd, ".mcp.json"), &proj) {
		add("project", proj.MCPServers)
	}
	var user struct {
		MCPServers map[string]any     `json:"mcpServers"`
		Projects   map[string]servers `json:"projects"`
	}
	if store.ReadJSON(filepath.Join(store.Home(), ".claude.json"), &user) {
		add("local", user.Projects[cwd].MCPServers)
		add("user", user.MCPServers)
	}
	var f servers
	if store.ReadJSON(filepath.Join(store.Home(), ".claude", "mcp.json"), &f) {
		add("file", f.MCPServers)
	}
	if out == nil {
		out = []MCPSource{}
	}
	return out
}

// ---------- slash commands without a model call ----------

// builtinCommands: CLI commands that work in -p sessions (checked against claude 2.1.x).
var builtinCommands = []string{"init", "compact", "context", "security-review", "code-review", "simplify", "debug", "verify", "batch", "recap", "insights"}

func cliCommandsCache() string { return filepath.Join(store.AppDir(), "cli-commands.json") }

// CommandsStale: no saved CLI command list, or it is older than 6 h (plugins or skills changed).
func CommandsStale() bool {
	st, err := os.Stat(cliCommandsCache())
	return err != nil || time.Since(st.ModTime()) > 6*time.Hour
}

// RememberCommands keeps the full list from an init event of a turn with commands enabled.
func RememberCommands(slash []string) {
	if len(slash) > 0 {
		_ = store.WriteJSON(cliCommandsCache(), slash)
	}
}

func mdNames(dir, prefix string, out map[string]bool) {
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
			return nil
		}
		rel, _ := filepath.Rel(dir, strings.TrimSuffix(p, ".md"))
		out[prefix+strings.ReplaceAll(rel, string(filepath.Separator), ":")] = true
		return nil
	})
}

func skillNames(dir, prefix string, out map[string]bool) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(dir, e.Name(), "SKILL.md")); err == nil {
			out[prefix+e.Name()] = true
		}
	}
}

// MarketplacePlugins: plugin name -> folder of the plugins found in ~/.claude/plugins/marketplaces/*/plugins/*.
func MarketplacePlugins() map[string]string {
	out := map[string]string{}
	dirs, _ := filepath.Glob(filepath.Join(store.Home(), ".claude", "plugins", "marketplaces", "*", "plugins", "*"))
	for _, d := range dirs {
		if st, err := os.Stat(filepath.Join(d, "skills")); err == nil && st.IsDir() {
			out[filepath.Base(d)] = d
		}
	}
	return out
}

// PluginIDs maps a plugin's command namespace ("mempalace") to its id ("mempalace@mempalace").
func PluginIDs() map[string]string {
	var f struct {
		Plugins map[string][]struct {
			InstallPath string `json:"installPath"`
		} `json:"plugins"`
	}
	store.ReadJSON(filepath.Join(store.Home(), ".claude", "plugins", "installed_plugins.json"), &f)
	out := map[string]string{}
	for id := range f.Plugins {
		out[strings.SplitN(id, "@", 2)[0]] = id
	}
	return out
}

// LocalCommands: slash commands and skills the CLI offers in cwd, found on disk: user, project
// and plugin commands/skills, the built-ins, and the last full list a session reported.
func LocalCommands(cwd string) (commands, skills []string) {
	cmds, sk := map[string]bool{}, map[string]bool{}
	for _, b := range builtinCommands {
		cmds[b] = true
	}
	var cached []string
	store.ReadJSON(cliCommandsCache(), &cached)
	for _, c := range cached {
		cmds[c] = true
	}
	home := filepath.Join(store.Home(), ".claude")
	mdNames(filepath.Join(home, "commands"), "", cmds)
	skillNames(filepath.Join(home, "skills"), "", sk)
	if cwd != "" {
		mdNames(filepath.Join(cwd, ".claude", "commands"), "", cmds)
		skillNames(filepath.Join(cwd, ".claude", "skills"), "", sk)
	}
	var f struct {
		Plugins map[string][]struct {
			InstallPath string `json:"installPath"`
		} `json:"plugins"`
	}
	store.ReadJSON(filepath.Join(home, "plugins", "installed_plugins.json"), &f)
	for id, inst := range f.Plugins {
		if len(inst) == 0 {
			continue
		}
		ns := strings.SplitN(id, "@", 2)[0] + ":"
		mdNames(filepath.Join(inst[0].InstallPath, "commands"), ns, cmds)
		skillNames(filepath.Join(inst[0].InstallPath, "skills"), ns, sk)
	}
	// Plugins of the user's marketplaces that are not installed: listed too (picking one enables it for that turn).
	for ns, dir := range MarketplacePlugins() {
		if _, ok := f.Plugins[ns+"@"+filepath.Base(filepath.Dir(filepath.Dir(dir)))]; ok {
			continue
		}
		skillNames(filepath.Join(dir, "skills"), ns+":", sk)
	}
	for s := range sk {
		cmds[s] = true // skills are invocable as /name too
	}
	toList := func(m map[string]bool) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	return toList(cmds), toList(sk)
}

// ConfiguredMCPServers: MCP servers from the user's Claude config that apply to cwd (the ones
// "/mcp" lists as connected): project .mcp.json, the project entry of ~/.claude.json, then the
// user's global ones. claude.ai connectors are not included (they cannot be passed by config).
func ConfiguredMCPServers(cwd string) map[string]map[string]any {
	out := map[string]map[string]any{}
	addAll := func(m map[string]any) {
		for k, v := range m {
			if cfg, ok := v.(map[string]any); ok && out[k] == nil {
				out[k] = cfg
			}
		}
	}
	type servers struct {
		MCPServers map[string]any `json:"mcpServers"`
	}
	var proj servers
	if store.ReadJSON(filepath.Join(cwd, ".mcp.json"), &proj) {
		addAll(proj.MCPServers)
	}
	var user struct {
		MCPServers map[string]any     `json:"mcpServers"`
		Projects   map[string]servers `json:"projects"`
	}
	if store.ReadJSON(filepath.Join(store.Home(), ".claude.json"), &user) {
		if p, ok := user.Projects[cwd]; ok {
			addAll(p.MCPServers)
		}
		addAll(user.MCPServers)
	}
	return out
}
