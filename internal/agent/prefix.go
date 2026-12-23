package agent

import (
	"slices"
	"strings"

	"github.com/open-ssl/harness_ade_core/prefix"

	"selfide/internal/claude"
)

// Stable session prefix.
//
// The prompt cache is a prefix cache: tools → system prompt → messages. Any change in the tool
// schemas or the system prompt between two turns of one CLI session makes the API re-write the
// whole conversation into the cache (2x input price for the 1h cache) instead of reading it
// (0.1x). Measured on IDE sessions: a mode switch at 446k context = 446k written tokens; a plan
// whose progress sat in the system prompt re-wrote everything on every ticked item.
//
// So the first turn of a session fixes the prefix (PrefixSnap). While the cache is warm, later
// turns reuse it byte for byte: the current mode's rules and per-message notes go into the
// message, and the current mode's tool limits are enforced by the --mode-guard hook (hooks are not
// part of the prompt). A cold session (no turn for ~55 min: the cache is gone anyway) or a new
// session takes a fresh snapshot of the current mode for free.

// PrefixSnap: the core's prefix snapshot plus the IDE mode it was built from (sub-agent models).
type PrefixSnap struct {
	Core   prefix.Snapshot `json:"core"`
	Mode   claude.Mode     `json:"mode"`
	Memory string          `json:"memory,omitempty"`
}

const prefixWarmMs = prefix.WarmMs

// subagentTools: the CLI's subagent tool under its current ("Agent") and old ("Task") name.
var subagentTools = []string{"Task", "Agent"}

func modeCaps(md claude.Mode) map[string]bool {
	return map[string]bool{"supervisor": md.Supervisor, "codeIndex": md.CodeIndex, "smartBash": md.SmartBash, "gui": md.GUI, "skills": md.Skills}
}

// stablePrefix fixes opts to the session's prefix (decided by harness_ade_core/prefix) and moves
// what changed into the message. Returns true when the session's earlier shape is kept (the
// caller rebuilds the IDE MCP config for it). Caller holds m.mu.
//
// all: the project's modes. A new (or cold) session starts with the union of their prompt shapes,
// so moving between modes later (Analysis → Plan → Code) never re-writes the cache; the current
// mode's limits are enforced by the guard from the first turn. nil = the current mode only.
func (m *Manager) stablePrefix(c *Chat, opts *claude.TurnOptions, sessionID string, notes []string, all []claude.Mode) bool {
	cur := opts.Mode
	warm := sessionID != "" && c.Prefix != nil && now()-c.Prefix.Core.At < prefixWarmMs
	var snap *prefix.Snapshot
	if c.Prefix != nil {
		snap = &c.Prefix.Core
	}
	turn := prefix.Turn{ModeID: cur.ID, ModeLabel: cur.Label, System: opts.ExtraSystem,
		Tools: claude.SchemaTools(cur, opts.ExtraAllowedTools, opts.ExtraTools), Deny: claude.BareTools(cur.DisallowedTools),
		Caps: modeCaps(cur), Notes: notes}
	if !warm {
		if len(all) == 0 {
			s, _ := prefix.Stabilize(nil, turn, false, now())
			c.Prefix = &PrefixSnap{Core: *s, Mode: cur, Memory: opts.MemoryInstructions}
			opts.Prompt = prefix.WithNotes(opts.Prompt, notes)
			return false
		}
		wide, uMode := unionTurn(turn, cur, all, opts)
		s, _ := prefix.Stabilize(nil, wide, false, now())
		c.Prefix = &PrefixSnap{Core: *s, Mode: uMode, Memory: opts.MemoryInstructions}
		snap = &c.Prefix.Core
	}
	_, r := prefix.Stabilize(snap, turn, true, now())
	ps := c.Prefix
	pre := r.Notes
	if strings.TrimSpace(opts.MemoryInstructions) != strings.TrimSpace(ps.Memory) {
		if opts.MemoryInstructions != "" {
			pre = append(pre, opts.MemoryInstructions)
		} else if ps.Memory != "" {
			pre = append(pre, "Long-term memory is off now: do not read or write it.")
		}
	}
	opts.ExtraSystem, opts.MemoryInstructions = r.System, ps.Memory
	if opts.Model == "" {
		opts.Model = claude.SessionModel(cur)
	}
	if r.Caps["supervisor"] && !ps.Mode.Supervisor {
		// Widened to a supervisor: its sub-agents take the models of the mode that asked for it.
		ps.Mode.Supervisor, ps.Mode.HeavyModel, ps.Mode.MidModel, ps.Mode.LightModel = true, cur.HeavyModel, cur.MidModel, cur.LightModel
	}
	shape := ps.Mode
	shape.ID, shape.Label = cur.ID, cur.Label
	shape.Supervisor, shape.CodeIndex, shape.SmartBash, shape.Skills = r.Caps["supervisor"], r.Caps["codeIndex"], r.Caps["smartBash"], r.Caps["skills"]
	// GUI tools (browser by default, DeskDive in the live view) are available in every mode: any agent
	// can look at a running interface and log in, not only the GUI mode.
	shape.GUI = true
	// The view is per turn (the composer switch), never the first turn's: it picks DeskDive or the browser.
	shape.GUIView = cur.GUIView
	shape.PermissionMode, shape.AllowedTools, shape.BashAllowlist = cur.PermissionMode, cur.AllowedTools, cur.BashAllowlist
	// The tiers of a supervisor turn are the current settings, in the same session: switching a
	// model in Settings applies to the next message (a snapshot, or a chat reloaded from disk,
	// must not keep an older tier). A non-supervisor turn only fills what the snapshot lacks.
	for _, t := range []struct{ dst, src *string }{{&shape.MidModel, &cur.MidModel}, {&shape.LightModel, &cur.LightModel}, {&shape.OpenCodeModel, &cur.OpenCodeModel}, {&shape.OpenCodeLightModel, &cur.OpenCodeLightModel}} {
		if cur.Supervisor || *t.dst == "" {
			*t.dst = *t.src
		}
	}
	shape.SafeGuard, shape.Efforts, shape.Effort = cur.SafeGuard, cur.Efforts, cur.Effort
	shape.Prefix, shape.Suffix, shape.PermissionIgnore = cur.Prefix, cur.Suffix, cur.PermissionIgnore
	shape.Integrations, shape.OnDemand, shape.Routing, shape.RoutingBackend = cur.Integrations, cur.OnDemand, cur.Routing, cur.RoutingBackend
	// --disallowedTools: bare names remove schemas (the session's); patterns are permission rules.
	dis := slices.Clone(r.Deny)
	for _, t := range cur.DisallowedTools {
		if strings.ContainsRune(t, '(') && !slices.Contains(dis, t) {
			dis = append(dis, t)
		}
	}
	shape.DisallowedTools = dis
	schema := r.Tools
	if schema == nil {
		schema = []string{}
	}
	opts.Mode, opts.Schema = shape, &schema
	if g := r.Guard; g != nil {
		guard := &claude.ModeGuard{Label: g.Label, Allow: g.Allow, Deny: g.Deny}
		if guard.Allow != nil && cur.Supervisor {
			for _, t := range subagentTools {
				if !slices.Contains(guard.Allow, t) {
					guard.Allow = append(guard.Allow, t)
				}
			}
		}
		opts.ModeGuard = guard
	}
	if !cur.Supervisor && shape.Supervisor && r.Guard == nil {
		opts.ModeGuard = &claude.ModeGuard{Label: cur.Label, Deny: slices.Clone(subagentTools)}
	} else if !cur.Supervisor && shape.Supervisor && opts.ModeGuard.Allow == nil && !slices.Contains(opts.ModeGuard.Deny, "Task") {
		opts.ModeGuard.Deny = append(opts.ModeGuard.Deny, subagentTools...)
	}
	if !cur.Skills && shape.Skills {
		// Skills stay in the session's prefix until it goes cold; the mode's "off" is enforced here.
		if opts.ModeGuard == nil {
			opts.ModeGuard = &claude.ModeGuard{Label: cur.Label}
		}
		opts.ModeGuard.Deny = append(opts.ModeGuard.Deny, "Skill")
	}
	opts.Prompt = prefix.WithNotes(opts.Prompt, pre)
	return true
}

// unionTurn: the widest prompt shape of the project's modes. Tools: the union (any unrestricted
// mode = unrestricted); removed schemas: only those every mode removes; capabilities that add
// tools (sub-agents, code index, smart bash) if any mode has them. Skills stay per mode: their
// listing is large and paid on every request, so they are added only when a mode needs them.
func unionTurn(t prefix.Turn, cur claude.Mode, all []claude.Mode, opts *claude.TurnOptions) (prefix.Turn, claude.Mode) {
	modes := []claude.Mode{cur}
	for _, md := range all {
		if md.ID != cur.ID {
			modes = append(modes, md)
		}
	}
	u := cur
	tools := t.Tools
	deny := t.Deny
	for _, md := range modes[1:] {
		mt := claude.SchemaTools(md, opts.ExtraAllowedTools, opts.ExtraTools)
		if tools != nil {
			if mt == nil {
				tools = nil
			} else {
				for _, x := range mt {
					if !slices.Contains(tools, x) {
						tools = append(tools, x)
					}
				}
			}
		}
		md := md
		deny = slices.DeleteFunc(slices.Clone(deny), func(x string) bool { return !slices.Contains(claude.BareTools(md.DisallowedTools), x) })
		u.CodeIndex = u.CodeIndex || md.CodeIndex
		u.SmartBash = u.SmartBash || md.SmartBash
		if md.Supervisor && !u.Supervisor {
			u.Supervisor = true
			if md.HeavyModel != "" {
				u.HeavyModel, u.MidModel, u.LightModel = md.HeavyModel, md.MidModel, md.LightModel
			}
		}
	}
	if u.Supervisor && tools != nil && !slices.Contains(tools, "Task") {
		tools = append(tools, "Task")
	}
	t.Tools, t.Deny, t.Caps = tools, deny, modeCaps(u)
	t.Caps["skills"] = cur.Skills
	u.Skills = cur.Skills
	return t, u
}
