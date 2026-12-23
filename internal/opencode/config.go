package opencode

import (
	"encoding/json"
	"slices"
	"strings"

	"selfide/internal/claude"
	"selfide/internal/workspaces"
)

// Prefix marks a model served by OpenCode ("opencode:provider/model").
const Prefix = "opencode:"

// IsModel: the id is an OpenCode model.
func IsModel(id string) bool { return strings.HasPrefix(id, Prefix) }

// ModelID strips the prefix: "opencode:opencode/big-pickle" → "opencode/big-pickle".
func ModelID(id string) string { return strings.TrimPrefix(id, Prefix) }

// LeadModel: the model that leads a turn (the override/routed model, else the mode's session model).
func LeadModel(m claude.Mode, override string) string {
	if override != "" {
		return override
	}
	return claude.SessionModel(m)
}

// toolKeys: Claude tool names → opencode permission keys.
var toolKeys = map[string]string{
	"Bash": "shell", "Edit": "edit", "Write": "edit", "MultiEdit": "edit", "NotebookEdit": "edit",
	"WebFetch": "webfetch", "WebSearch": "websearch", "Task": "task", "Agent": "task",
	"Read": "read", "Grep": "grep", "Glob": "glob", "LS": "list", "TodoWrite": "todowrite",
}

// Permission builds opencode permission rules from the mode. Later rules win in opencode.
func Permission(m claude.Mode) map[string]any {
	perm := map[string]any{}
	for _, t := range m.DisallowedTools {
		if k := toolKeys[strings.SplitN(t, "(", 2)[0]]; k != "" {
			perm[k] = "deny"
		}
	}
	if m.SafeGuard {
		for k, v := range SafePermission(m.BashAllowlist) {
			perm[k] = v
		}
	}
	return perm
}

// SafePermission: the Safe mode guard (internal/safeguard) as opencode permission rules, best
// effort. Default deny for shell; only allowlisted command prefixes run; any chaining, piping,
// substitution or redirection is denied outright, and so are file edits.
//
// Gaps vs the Claude PreToolUse hook (safeguard.Classify): no read-only SQL detection, no
// heredoc analysis, no per-segment allowlist matching of chained commands (they are simply
// denied), no "approve once" round-trip from the IDE, and MCP tools are not filtered.
func SafePermission(allow []string) map[string]any {
	shell := map[string]any{"*": "deny"}
	for _, a := range allow {
		if a = strings.TrimSpace(a); a != "" {
			shell[a] = "allow"
			shell[a+" *"] = "allow"
		}
	}
	// Listed last so they override the allowlist (opencode: the last matching rule wins).
	// "*" in the allowlist = all commands allowed: chaining, pipes and substitution are fine
	// (ssh host 'cd x && grep y | head'); writes, sudo and rm stay blocked.
	denied := []string{"*;*", "*&&*", "*||*", "*|*", "*>*", "*<*", "*$(*", "*`*", "*sudo*", "*rm *"}
	if slices.Contains(allow, "*") {
		denied = []string{"*>*", "*sudo*", "*rm *"}
	}
	for _, p := range denied {
		shell[p] = "deny"
	}
	return map[string]any{"shell": orderedRules(shell, allow), "edit": "deny", "webfetch": "deny", "websearch": "deny"}
}

// orderedRules keeps "*" first and the deny patterns last (encoded in that order by MarshalJSON).
type rules []rule
type rule struct{ pat, act string }

func (r rules) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	for i, x := range r {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(x.pat)
		v, _ := json.Marshal(x.act)
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

func orderedRules(m map[string]any, allow []string) rules {
	out := rules{{"*", "deny"}}
	n := 0 // rules before the sorted deny patterns
	if slices.Contains(allow, "*") {
		out[0].act = "allow"
	}
	for _, a := range allow {
		if a = strings.TrimSpace(a); a != "" && a != "*" {
			out = append(out, rule{a, "allow"}, rule{a + " *", "allow"})
			n += 2
		}
	}
	for k, v := range m {
		if s, _ := v.(string); s == "deny" && k != "*" {
			out = append(out, rule{k, "deny"})
		}
	}
	slices.SortStableFunc(out[1+n:], func(a, b rule) int { return strings.Compare(a.pat, b.pat) })
	return out
}

// MCP converts the Claude --mcp-config JSON ({"mcpServers":{…}}) into opencode's "mcp" section.
func MCP(inline string) map[string]any {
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

// Agents: the supervisor's OpenCode tiers as opencode subagents, each on the model its cognitive
// role is bound to: the helper is the scout (read-only lookups), the implementer the executor, the
// reviewer the reviewer (read-only); a role bound on a model of its own keeps it. The permission
// rules do not change with the role (the helper and the reviewer never edit or run a shell). A
// Claude tier is not an opencode agent (opencode cannot run Claude Code models through the user's
// subscription): the lead reaches it through claude_ask / claude_run. No stand-ins.
func Agents(m claude.Mode, lead string) map[string]any {
	if !m.Supervisor {
		return nil
	}
	out := map[string]any{}
	// The role models; a mode with no roles keeps the light/mid tiers as before.
	roleModel := func(role, cur string) string {
		if m.Roles == nil {
			return cur
		}
		if b, ok := claude.MergeRoles(m, nil)[role]; ok {
			if b.Disabled {
				return ""
			}
			if IsModel(b.Model) {
				return ModelID(b.Model)
			}
		}
		return cur
	}
	if l := roleModel(claude.RoleScout, m.OpenCodeLightModel); l != "" && l != lead {
		out[claude.HelperAgent] = map[string]any{"mode": "subagent", "model": l, "permission": map[string]any{"edit": "deny", "shell": "deny"},
			"description": "Fast helper for small sub-tasks: finding files, reading and summarizing code, grepping, short lookups.",
			"prompt":      claude.WithSubagentRule(claude.Prompt("helper", nil))}
	}
	exec := roleModel(claude.RoleExecutor, m.OpenCodeModel)
	if exec != "" && exec != lead && canEdit(m) {
		out[claude.ImplementerAgent] = map[string]any{"mode": "subagent", "model": exec,
			"description": "Executor for well-specified changes: implement a concrete plan step, write unit tests, refactor within 1-3 files.",
			"prompt":      claude.WithSubagentRule(claude.Prompt("implementer", nil))}
	}
	// The reviewer keeps its own role model even when the executor has none.
	if rev := roleModel(claude.RoleReviewer, exec); rev != "" && rev != lead {
		out[claude.ReviewerAgent] = map[string]any{"mode": "subagent", "model": rev, "permission": map[string]any{"edit": "deny"},
			"description": "Reviews a diff, or analyzes a part of the code in depth, and reports concrete findings; read-only.",
			"prompt":      claude.WithSubagentRule(claude.Prompt("reviewer", nil))}
	}
	return out
}

func canEdit(m claude.Mode) bool {
	return !slices.Contains(m.DisallowedTools, "Edit") && m.PermissionMode != "plan" && !m.SafeGuard
}

// SupervisorPrompt: the lead's rules with every tier named by who runs it and on which model;
// a tier that is not set stays with the lead ("yourself"), never on a stand-in model.
func SupervisorPrompt(m claude.Mode, lead, mcpInline string) string {
	agents := Agents(m, lead)
	sub := func(name string) string {
		if a, ok := agents[name].(map[string]any); ok {
			return `the "` + name + `" subagent (task tool, model ` + a["model"].(string) + `)`
		}
		return ""
	}
	helper, impl, rev := sub(claude.HelperAgent), sub(claude.ImplementerAgent), sub(claude.ReviewerAgent)
	if helper == "" && strings.Contains(mcpInline, "SELF_IDE_CLAUDE_ASK_MODEL") {
		helper = "the claude_ask tool of the selfide server (light Claude model, read-only)"
	}
	if impl == "" && canEdit(m) && strings.Contains(mcpInline, "SELF_IDE_CLAUDE_RUN_MODEL") {
		impl = "the claude_run tool of the selfide server (mid Claude model)"
	}
	if helper == "" {
		helper = "yourself (no light tier is set)"
	}
	if rev == "" {
		rev = "yourself (no mid tier is set)"
	}
	vars := map[string]string{"lead": "You are the supervisor", "helper": helper, "reviewer": rev}
	if impl != "" {
		vars["implementer"] = impl
		return claude.Prompt("supervisor", vars)
	}
	return claude.Prompt("supervisorLite", vars)
}

// Config: the per-turn OPENCODE_CONFIG. instructions: files with the turn's system text.
func Config(m claude.Mode, lead, mcpInline string, instructions []string) map[string]any {
	cfg := map[string]any{"$schema": "https://opencode.ai/config.json"}
	if mcp := MCP(mcpInline); len(mcp) > 0 {
		cfg["mcp"] = mcp
	}
	if p := Permission(m); len(p) > 0 {
		cfg["permission"] = p
	}
	if a := Agents(m, lead); len(a) > 0 {
		cfg["agent"] = a
	}
	if len(instructions) > 0 {
		cfg["instructions"] = instructions
	}
	if rc := workspaces.ReasoningConfig(reasoningByModel(m, lead)); rc != nil {
		cfg["provider"] = rc["provider"]
	}
	return cfg
}

// reasoningByModel: the reasoningEffort of each OpenCode model of the turn, from the thinking switch
// and effort of the cognitive role it runs as (a role binding with its own effort/thinking wins);
// off unless the mode turns it on. A mode with no roles keeps its tier mapping; the lead's tier wins
// when one model serves two.
func reasoningByModel(m claude.Mode, lead string) map[string]string {
	by := map[string]string{}
	roles := claude.MergeRoles(m, nil)
	add := func(model, tier, role string) {
		if model == "" {
			return
		}
		id := workspaces.ResolveOpenCodeModel(ModelID(model))
		if m.Roles != nil {
			if b, ok := roles[role]; ok && !b.Disabled && b.Model != "" {
				by[id] = workspaces.ReasoningFor(id, b.Thinking, b.Effort)
				return
			}
		}
		by[id] = workspaces.ReasoningFor(id, claude.TierThinking(m, tier), claude.TierEffort(m, tier))
	}
	add(m.OpenCodeLightModel, "light", claude.RoleScout)
	add(m.OpenCodeModel, "mid", claude.RoleExecutor)
	add(lead, claude.SessionTier(m), claude.RoleForTier(claude.SessionTier(m)))
	return by
}

// Args: argv of `opencode run` for a turn (the message goes on stdin).
// --standalone: the shared background service ignores OPENCODE_CONFIG and the turn's env.
func Args(m claude.Mode, lead, sessionID string) []string {
	args := []string{"run", "--standalone", "--format", "json", "-m", lead}
	if sessionID != "" {
		args = append(args, "--session", sessionID)
	}
	if m.PermissionMode == "plan" {
		args = append(args, "--agent", "plan")
	}
	// Safe: nothing is auto-approved; rules not allowed explicitly are refused (no prompt in run).
	if !m.SafeGuard {
		args = append(args, "--auto")
	}
	return args
}
