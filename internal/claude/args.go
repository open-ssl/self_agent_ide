// Package claude: CLI args, stream-json parser, process runner.
package claude

import (
	"encoding/json"
	"errors"
	"selfide/internal/agentcfg"
	"selfide/internal/imgctx"
	"slices"
	"strings"
)

// Mode mirrors AgentMode (src/shared/types.ts) — only what the backend needs.
type Mode struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	HeavyModel string `json:"heavyModel"`
	LightModel string `json:"lightModel"`
	// MidModel: executor tier between light and heavy ("" = global default).
	MidModel string `json:"midModel"`
	// Routing: "auto" = the router picks tier and effort per turn; "" / "off" = fixed by the mode.
	Routing string `json:"routing"`
	// OpenCodeModel: set by the workspace (midBackend "opencode"): the implementer delegates edits to
	// the opencode_run tool with this "provider/model". Not stored in modes.
	OpenCodeModel string `json:"-"`
	// OpenCodeLightModel: the light tier is an OpenCode model; helper forwards lookups to opencode_ask.
	OpenCodeLightModel string `json:"-"`
	// RoutingBackend: which model classifies the turn when Routing is "auto": "" (auto chain), "ollama", "apple" or "claude".
	RoutingBackend string `json:"routingBackend"`
	// CodeIndex: give the agent find_symbol / outline (deterministic navigation, no LLM).
	CodeIndex bool `json:"codeIndex"`
	// SmartBash: the smart_bash tool (compressed command output); never in Safe or read-only modes.
	SmartBash bool `json:"smartBash"`
	// GUI: computer/browser control tools (internal/gui).
	GUI bool `json:"gui"`
	// GUIView: "live" = DeskDive on the real screen; "" / "background" = a headless browser.
	GUIView string `json:"guiView"`
	// GUIDelegate: a Claude model (e.g. "haiku") that runs the GUI tools for the lead in any mode, so screen steps are fast and cheap; "" = the lead uses them itself.
	GUIDelegate string `json:"guiDelegate"`
	Supervisor  bool   `json:"supervisor"`
	Primary     string `json:"primary"`
	// MinTier / MaxTier: bounds for Auto routing (light | mid | heavy); "" = derived, see TierBounds.
	MinTier         string   `json:"minTier,omitempty"`
	MaxTier         string   `json:"maxTier,omitempty"`
	Prefix          string   `json:"prefix"`
	Suffix          string   `json:"suffix"`
	PermissionMode  string   `json:"permissionMode"`
	AllowedTools    []string `json:"allowedTools"`
	DisallowedTools []string `json:"disallowedTools"`
	SafeGuard       bool     `json:"safeGuard"`
	BashAllowlist   []string `json:"bashAllowlist"`
	Effort          string   `json:"effort"`
	// Efforts: reasoning effort per tier ("heavy", "mid", "light"); a tier without one uses Effort
	// (the main agent) or the CLI default (sub-agents).
	Efforts map[string]string `json:"efforts,omitempty"`
	// Thinking: the reasoning switch per tier for OpenCode (DeepSeek) models; off unless set.
	Thinking map[string]bool `json:"thinking,omitempty"`
	// Roles: explicit cognitive role bindings (see roles.go). nil = legacy behaviour: the
	// global roles are not applied and every role inherits the tier mapping. A nil role binding
	// disables it; empty fields inherit.
	Roles map[string]*RoleBinding `json:"roles,omitempty"`
	// Tools: explicit built-in tool set (--tools); empty = derived from AllowedTools or the CLI default.
	Tools []string `json:"tools"`
	// Pipeline: pre_check → execution → post_check of the mode (agentcfg.Pipeline); nil = execution only.
	Pipeline *agentcfg.Pipeline `json:"pipeline,omitempty"`
	// Skills: the workspace's skills are available (otherwise --disable-slash-commands).
	Skills bool `json:"skills"`
	// Integrations: workspace integrations always connected in this mode.
	Integrations []string `json:"integrations"`
	// OnDemand: other integrations may be connected for a turn (nil = yes).
	OnDemand *bool `json:"onDemand"`
	// PermissionIgnore: rules the user chose never to be asked about again.
	PermissionIgnore []string `json:"permissionIgnore"`
}

func (m Mode) AllowsOnDemand() bool { return m.OnDemand == nil || *m.OnDemand }

// PermissionModeArg: the CLI value for a mode's permission mode. The IDE's "auto" means "edits
// and commands run without asking", but the CLI's own "auto" mode holds risky Bash calls (git
// push, deploys) for a server-side classifier and denies them in a headless turn, where nobody
// can approve them: the same intent is the CLI's bypassPermissions. Every other mode keeps its
// permission mode as is (Safe, plan and read-only modes are untouched).
func PermissionModeArg(pm string) string {
	if pm == "auto" {
		return "bypassPermissions"
	}
	return pm
}

// EffectiveGuard: the single place where the mode's settings decide the tool guard. An unrestricted
// (Code/auto) mode never loses file tools to a stale snapshot, router or orchestration guard:
// the allow-list is dropped and only the mode's own disallowed tools plus non-file denies stay.
func (m Mode) EffectiveGuard(g *ModeGuard) *ModeGuard {
	if g == nil || !m.Unrestricted() {
		return g
	}
	fileTools := []string{"Read", "Edit", "Write", "MultiEdit", "NotebookEdit", "Glob", "Grep", "LS", "Bash"}
	out := &ModeGuard{Label: g.Label}
	for _, t := range g.Deny {
		if !slices.Contains(fileTools, t) || slices.Contains(m.DisallowedTools, t) {
			out.Deny = append(out.Deny, t)
		}
	}
	return out
}

// Unrestricted: the mode runs actions without asking (the IDE's auto permission mode).
func (m Mode) Unrestricted() bool {
	return m.PermissionMode == "auto" || m.PermissionMode == "bypassPermissions"
}

// AllowsAllBash: the auto mode restricts no tools, so Bash is allowed as a whole. A mode with an
// explicit allowed list keeps that list (and one that disallows Bash keeps it out).
func (m Mode) AllowsAllBash() bool {
	return m.PermissionMode == "auto" && len(m.AllowedTools) == 0 && !slices.Contains(m.DisallowedTools, "Bash")
}

// UsesSafeGuard: the Safe hook is attached to a Safe mode only. The auto mode is unrestricted by
// definition and never gets the hook, even with a leftover safeGuard flag.
func (m Mode) UsesSafeGuard() bool {
	return m.SafeGuard && !m.Unrestricted()
}

type ArgsContext struct {
	SessionID         string
	ExtraAllowedTools []string
	SafeSettingsPath  string
	MCPConfigPath     string
	// MemoryMCPConfig: --mcp-config file with the memory MCP server (memory on, server-backed).
	MemoryMCPConfig string
	// DisabledPlugins: the user's globally enabled plugins, switched off for this process.
	DisabledPlugins []string
	// EnabledPlugins: plugins the workspace allows (kept on).
	EnabledPlugins []string
	// MCPInline: --mcp-config JSON with this turn's integrations.
	MCPInline string
	// ClaudeAI: the workspace lets claude.ai connectors load (drops --strict-mcp-config); DenyMCP is
	// then blocked by name: every other configured server and the connectors not allowed.
	ClaudeAI bool
	DenyMCP  []string
	// PluginDir: the workspace's skills plugin (used only when the mode allows skills).
	PluginDir string
	// PluginDirs: extra plugin folders (a marketplace plugin picked with /plugin:skill that is not installed).
	PluginDirs []string
	// ExtraSystem: appended to the system prompt (integration catalog).
	ExtraSystem string
	// ExtraTools: added to a restricted tool set (--tools), e.g. Edit for the plan file.
	ExtraTools []string
	// EditOnly: in a read-only mode, the one file Edit may change (guarded by EditOnlyHook).
	EditOnly     string
	EditOnlyHook string // command of the --edit-only hook
	// ImageHook: command of the --image-hook Read hook ("" = off); ImageOptions: its JSON limits.
	ImageHook    string
	ImageOptions string
	Model        string
	Effort       string
	AddDirs      []string
	// MemoryInstructions: long-term memory text for the system prompt ("" = memory off).
	MemoryInstructions string
	// ModeGuard: the current mode's tool limits, enforced by a PreToolUse hook while the session
	// keeps an earlier mode's tool schemas (stable cached prefix). ModeGuardHook: its command.
	ModeGuard     *ModeGuard
	ModeGuardHook string
	// Schema: the exact built-in tool set (--tools) to keep the session's prefix; nil = derive
	// from the mode, empty = no --tools flag (CLI default set).
	Schema *[]string
}

// ModeGuard: tools the current mode may use. Allow empty = any built-in; MCP tools always pass.
type ModeGuard struct {
	Label string   `json:"label"`
	Allow []string `json:"allow,omitempty"`
	Deny  []string `json:"deny,omitempty"`
}

// EnvModeGuard carries the ModeGuard JSON to the hook.
const EnvModeGuard = "SELF_IDE_MODE_GUARD"

// SchemaTools: the built-in tools whose schemas the session gets (--tools), nil = CLI default.
func SchemaTools(m Mode, extraAllowed, extraTools []string) []string {
	var allowed []string
	for _, t := range append(slices.Clone(m.AllowedTools), extraAllowed...) {
		if !slices.Contains(allowed, t) {
			allowed = append(allowed, t)
		}
	}
	tools := builtinTools(m.Tools)
	if len(tools) == 0 && len(m.AllowedTools) > 0 {
		tools = builtinTools(allowed)
	}
	if len(tools) == 0 {
		return nil
	}
	for _, t := range extraTools {
		if !slices.Contains(tools, t) {
			tools = append(tools, t)
		}
	}
	return tools
}

// BareTools: entries without a pattern ("Edit", not "Bash(rm:*)"): these remove tool schemas.
func BareTools(l []string) []string {
	var out []string
	for _, t := range l {
		if !strings.ContainsRune(t, '(') {
			out = append(out, t)
		}
	}
	return out
}

// Cascade subagents of a supervisor mode: the heavy model plans and delegates by tier.
const OpenCodeRunToolName = "mcp__selfide__opencode_run"

// OpenCodeReviewToolName: read-only work of the OpenCode mid model (review, in-depth analysis).
const OpenCodeReviewToolName = "mcp__selfide__opencode_review"
const OpenCodeAskToolName = "mcp__selfide__opencode_ask"

const (
	HelperAgent      = "helper"      // light, read-only lookups
	ImplementerAgent = "implementer" // mid, edits by a ready plan
	ReviewerAgent    = "reviewer"    // mid, read-only diff review
)

// TierModel returns the model of a tier: light | mid | heavy.
func TierModel(m Mode, tier string) string {
	switch tier {
	case "light":
		return m.LightModel
	case "mid":
		if m.MidModel != "" {
			return m.MidModel
		}
		return m.HeavyModel
	}
	return m.HeavyModel
}

// SessionTier: the tier the main agent runs on.
func SessionTier(m Mode) string {
	if m.Supervisor || m.Primary == "" {
		return "heavy"
	}
	return m.Primary
}

// SubagentReadRule: the same reading hygiene as the main agent's (large files are also blocked
// by the Read hook, which runs for subagents too).
const SubagentReadRule = "Grep first, then Read only the needed ranges with offset/limit; never Read a large file (over ~500 lines) whole, never re-read a range you have."

var tierRank = map[string]int{"light": 0, "mid": 1, "heavy": 2}

// TierBounds: the tiers Auto routing may pick in a mode. The same rule for every mode and
// command, from the mode's properties, never its id:
//   - max: MaxTier, else heavy for a heavy-led or supervisor mode, else one tier above the
//     session's tier (a light-led mode may escalate to mid, never to heavy on its own);
//   - min: MinTier, else mid for planning (permission mode "plan"), else light.
func TierBounds(m Mode) (lo, hi string) {
	hi = m.MaxTier
	if _, ok := tierRank[hi]; !ok {
		hi = "heavy"
		if st := SessionTier(m); st != "heavy" {
			hi = "mid"
		}
	}
	lo = m.MinTier
	if _, ok := tierRank[lo]; !ok {
		lo = "light"
		if m.PermissionMode == "plan" {
			lo = "mid"
		}
	}
	if tierRank[lo] > tierRank[hi] {
		lo = hi
	}
	return lo, hi
}

// TierEffort: the mode's effort for a tier; the main agent's tier falls back to Effort.
func TierEffort(m Mode, tier string) string {
	if e := m.Efforts[tier]; e != "" {
		return e
	}
	if tier == SessionTier(m) {
		return m.Effort
	}
	return ""
}

// TierThinking: whether the tier's OpenCode model may reason (default off).
func TierThinking(m Mode, tier string) bool { return m.Thinking[tier] }

// withEffort adds "effort" to a sub-agent definition when the tier has one.
func withEffort(def map[string]any, m Mode, tier string) map[string]any {
	if e := TierEffort(m, tier); e != "" {
		def["effort"] = e
	}
	return def
}

func SessionModel(m Mode) string {
	tier := SessionTier(m)
	if b := ResolveBinding(m, RoleForTier(tier), nil); !b.Disabled {
		if b.Model != "" {
			return b.Model
		}
	}
	return TierModel(m, tier)
}

// ClaudeModel: id unless it is an OpenCode model ("opencode:…"), then "" (no stand-in model).
func ClaudeModel(id string) string {
	if strings.HasPrefix(id, "opencode:") || strings.HasPrefix(id, "codex:") {
		return ""
	}
	return id
}

// BuildArgs returns argv and extra env for one `claude -p` turn.
func BuildArgs(m Mode, ctx ArgsContext) ([]string, map[string]string, error) {
	// Lean by default: no global MCP servers, skills or plugins; what the turn needs is explicit.
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose"}
	if !ctx.ClaudeAI {
		args = append(args, "--strict-mcp-config")
	}
	if m.Skills {
		if ctx.PluginDir != "" {
			args = append(args, "--plugin-dir", ctx.PluginDir)
		}
		for _, d := range ctx.PluginDirs {
			args = append(args, "--plugin-dir", d)
		}
	} else {
		// The CLI cannot filter global skills one by one: modes without skills get none.
		args = append(args, "--disable-slash-commands")
	}
	env := map[string]string{}
	model := ctx.Model
	if model == "" {
		model = SessionModel(m)
	}
	// OpenCode-led turns run on the OpenCode backend and OpenCode tiers are split off in
	// agent.modes(); an "opencode:" id never reaches a Claude flag and is never replaced.
	if strings.HasPrefix(model, "opencode:") {
		return nil, nil, errors.New("The lead model " + model + " is not a Claude model: this turn must run on the OpenCode backend")
	}
	if strings.HasPrefix(model, "codex:") {
		return nil, nil, errors.New("The lead model " + model + " is not a Claude model: this turn must run on the Codex backend")
	}
	m.LightModel = ClaudeModel(m.LightModel)
	m.MidModel = ClaudeModel(m.MidModel)
	m.HeavyModel = ClaudeModel(m.HeavyModel)
	args = append(args, "--model", model)
	effort := ctx.Effort
	if effort == "" {
		effort = TierEffort(m, SessionTier(m))
	}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	args = append(args, "--permission-mode", PermissionModeArg(m.PermissionMode))

	var allowed []string
	for _, t := range append(slices.Clone(m.AllowedTools), ctx.ExtraAllowedTools...) {
		if !slices.Contains(allowed, t) {
			allowed = append(allowed, t)
		}
	}
	// Auto mode: Bash as a whole runs without asking (the CLI's "auto" would hold git push and
	// deploys for its classifier, which cannot answer in -p).
	if m.AllowsAllBash() && !slices.Contains(allowed, "Bash") {
		allowed = append(allowed, "Bash")
	}
	if len(allowed) > 0 {
		args = append(args, "--allowedTools", join(allowed))
	}
	// --allowedTools only skips permission prompts; --tools is what removes the other schemas.
	tools := SchemaTools(m, ctx.ExtraAllowedTools, ctx.ExtraTools)
	if ctx.Schema != nil {
		tools = *ctx.Schema
	}
	if len(tools) > 0 {
		args = append(args, "--tools", join(tools))
	}
	if dis := append(slices.Clone(m.DisallowedTools), ctx.DenyMCP...); len(dis) > 0 {
		args = append(args, "--disallowedTools", join(dis))
	}
	var system []string
	// A supervisor turn is orchestrated by the harness (agent/orchestrate.go): the lead gets no sub-agents here.
	agents := map[string]any{}
	if len(agents) > 0 {
		b, _ := json.Marshal(agents)
		args = append(args, "--agents", string(b))
	}
	system = append(system, SystemRules()...)
	if ctx.MemoryInstructions != "" {
		system = append(system, ctx.MemoryInstructions)
	}
	if ctx.ExtraSystem != "" {
		system = append(system, ctx.ExtraSystem)
	}
	// One flag only: a second --append-system-prompt would replace the first.
	if len(system) > 0 {
		args = append(args, "--append-system-prompt", strings.Join(system, "\n\n"))
	}
	safePath := ""
	if m.UsesSafeGuard() {
		if ctx.SafeSettingsPath == "" {
			return nil, nil, errors.New("Safe mode: hook settings file not found")
		}
		safePath = ctx.SafeSettingsPath
		al := m.BashAllowlist
		if al == nil {
			al = []string{}
		}
		b, _ := json.Marshal(al)
		env["SELF_IDE_BASH_ALLOWLIST"] = string(b)
	}
	off := slices.DeleteFunc(slices.Clone(ctx.DisabledPlugins), func(p string) bool { return slices.Contains(ctx.EnabledPlugins, p) })
	hook := ""
	if ctx.EditOnly != "" {
		env["SELF_IDE_EDIT_ONLY"] = ctx.EditOnly
		if !m.UsesSafeGuard() { // the Safe hook already honours SELF_IDE_EDIT_ONLY
			hook = ctx.EditOnlyHook
		}
	}
	if ctx.ImageHook != "" && ctx.ImageOptions != "" {
		env[imgctx.EnvOptions] = ctx.ImageOptions
	}
	if ctx.ImageHook != "" {
		// One id per turn: the hook blocks re-reading a range only within the turn (older results
		// may have been shrunk after the turn, so a re-read then is legitimate).
		env[imgctx.EnvTurn] = imgctx.NewTurnID()
	}
	ctx.ModeGuard = m.EffectiveGuard(ctx.ModeGuard)
	if ctx.ModeGuard != nil && ctx.ModeGuardHook != "" {
		b, _ := json.Marshal(ctx.ModeGuard)
		env[EnvModeGuard] = string(b)
	} else {
		ctx.ModeGuardHook = ""
	}
	st, err := settingsJSON(off, ctx.EnabledPlugins, safePath, hook, ctx.ImageHook, ctx.ModeGuardHook)
	if err != nil {
		return nil, nil, err
	}
	if st != "" {
		args = append(args, "--settings", st)
	}
	if ctx.MemoryMCPConfig != "" {
		args = append(args, "--mcp-config", ctx.MemoryMCPConfig)
	}
	if ctx.MCPInline != "" {
		args = append(args, "--mcp-config", ctx.MCPInline)
	}
	if ctx.MCPConfigPath != "" {
		args = append(args, "--mcp-config", ctx.MCPConfigPath)
	}
	for _, d := range ctx.AddDirs {
		args = append(args, "--add-dir", d)
	}
	if ctx.SessionID != "" {
		args = append(args, "--resume", ctx.SessionID)
	}
	return args, env, nil
}

func join(s []string) string {
	out := ""
	for i, x := range s {
		if i > 0 {
			out += ","
		}
		out += x
	}
	return out
}

// Built-in tools of the CLI (for --tools). MCP tools (mcp__…) and unknown names are left to
// --allowedTools only.
var builtins = map[string]bool{"Bash": true, "Edit": true, "Glob": true, "Grep": true, "MultiEdit": true, "NotebookEdit": true,
	"Read": true, "Task": true, "Agent": true, "TodoWrite": true, "WebFetch": true, "WebSearch": true, "Write": true, "BashOutput": true, "KillShell": true}

func builtinTools(allowed []string) []string {
	var out []string
	for _, t := range allowed {
		if i := strings.IndexByte(t, '('); i > 0 {
			t = t[:i] // Bash(git:*) → Bash
		}
		if builtins[t] && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}
